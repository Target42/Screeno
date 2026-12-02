// Package schedule entscheidet, welches Zeitfenster einer Gruppe jetzt gilt.
//
// Ein Fenster hat Wochentage und eine Uhrzeit von einschließlich Start bis
// ausschließlich Ende. 22:00–06:00 läuft über Mitternacht: am Folgetag früh
// gilt es noch, wenn der Vortag ausgewählt ist. 22:00–00:00 endet um Mitternacht
// und wird als 22:00–24:00 gespeichert. Trifft kein Fenster zu, bleibt die
// Standard-Schleife. Die Uhr ist Europe/Berlin, bis ein Standort eine andere Zone liefert.
package schedule

import (
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"screeno/server/internal/domain"
)

const minutesPerDay = 24 * 60

var (
	// ErrWeekday meint einen fehlenden, doppelten oder unbekannten Wochentag.
	ErrWeekday = errors.New("schedule: weekday")
	// ErrClock meint eine Uhrzeit, die nicht HH:MM ist. 24:00 ist nur als Ende erlaubt.
	ErrClock = errors.New("schedule: clock")
	// ErrEmpty meint Start und Ende auf derselben Minute.
	ErrEmpty = errors.New("schedule: empty")
)

var weekdayNames = [7]string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

var berlin = func() *time.Location {
	loc, err := time.LoadLocation(domain.DefaultTimezone)
	if err != nil {
		panic(err)
	}
	return loc
}()

// Berlin ist die Zone, in der Zeitfenster gelten, solange das Display keinen Standort hat.
func Berlin() *time.Location { return berlin }

// Window ist ein Zeitfenster. Weekdays: Bit 0 ist Montag, Bit 6 ist Sonntag.
type Window struct {
	ID          string
	Weekdays    uint8
	StartMinute int
	EndMinute   int
}

// ParseWeekdays liest mon…sun. Die Reihenfolge im Ergebnis ist immer Montag bis Sonntag.
func ParseWeekdays(names []string) (uint8, error) {
	if len(names) == 0 {
		return 0, ErrWeekday
	}
	var bits uint8
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		day, ok := weekdayIndex(name)
		if !ok || seen[name] {
			return 0, ErrWeekday
		}
		seen[name] = true
		bits |= 1 << day
	}
	return bits, nil
}

// FormatWeekdays liefert die gesetzten Tage von Montag bis Sonntag.
func FormatWeekdays(bits uint8) []string {
	out := make([]string, 0, 7)
	for i := 0; i < 7; i++ {
		if bits&(1<<uint(i)) != 0 {
			out = append(out, weekdayNames[i])
		}
	}
	return out
}

// ParseClock liest HH:MM. 24:00 ist 1440 und nur als Ende sinnvoll.
func ParseClock(s string) (int, error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, ErrClock
	}
	hour, errH := parseTwo(s[:2])
	minute, errM := parseTwo(s[3:])
	if errH != nil || errM != nil || hour < 0 || hour > 24 || minute < 0 || minute > 59 || (hour == 24 && minute != 0) {
		return 0, ErrClock
	}
	return hour*60 + minute, nil
}

// FormatClock schreibt HH:MM. 1440 wird 24:00.
func FormatClock(minute int) string {
	if minute == minutesPerDay {
		return "24:00"
	}
	return fmt.Sprintf("%02d:%02d", minute/60, minute%60)
}

// Normalize macht aus 22:00–00:00 ein Ende um Mitternacht und lehnt leere Fenster ab.
func Normalize(start, end int) (int, int, error) {
	if start < 0 || start >= minutesPerDay || end < 0 || end > minutesPerDay {
		return 0, 0, ErrClock
	}
	if end == 0 && start > 0 {
		end = minutesPerDay
	}
	if start == end {
		return 0, 0, ErrEmpty
	}
	return start, end, nil
}

// Active liefert die ID des Fensters, das jetzt gilt.
// Treffen mehrere zu, gewinnt die kleinste ID. Überschneidungen lehnt der Server beim Speichern ab.
func Active(windows []Window, now time.Time, loc *time.Location) (string, bool) {
	if loc == nil {
		loc = berlin
	}
	local := now.In(loc)
	chosen := ""
	for _, w := range windows {
		if !covers(w, local) {
			continue
		}
		if chosen == "" || w.ID < chosen {
			chosen = w.ID
		}
	}
	return chosen, chosen != ""
}

// Overlaps meldet, ob zwei Fenster irgendwann gleichzeitig gelten.
func Overlaps(a, b Window) bool {
	for _, left := range spans(a) {
		for _, right := range spans(b) {
			if left[0] < right[1] && right[0] < left[1] {
				return true
			}
		}
	}
	return false
}

func covers(w Window, local time.Time) bool {
	minute := local.Hour()*60 + local.Minute()
	today := weekdayBit(local.Weekday())
	if w.StartMinute < w.EndMinute {
		if minute < w.StartMinute || minute >= w.EndMinute {
			return false
		}
		return w.Weekdays&today != 0
	}
	if minute >= w.StartMinute {
		return w.Weekdays&today != 0
	}
	if minute < w.EndMinute {
		yesterday := weekdayBit(local.AddDate(0, 0, -1).Weekday())
		return w.Weekdays&yesterday != 0
	}
	return false
}

// spans legt jedes Fenster auf eine Woche aus Minuten, halb offen.
// Ein Fenster über Mitternacht belegt den Abend des gewählten Tags und den Morgen des Folgetags.
func spans(w Window) [][2]int {
	var out [][2]int
	for day := 0; day < 7; day++ {
		if w.Weekdays&(1<<uint(day)) == 0 {
			continue
		}
		base := day * minutesPerDay
		if w.StartMinute < w.EndMinute {
			out = append(out, [2]int{base + w.StartMinute, base + w.EndMinute})
			continue
		}
		out = append(out, [2]int{base + w.StartMinute, base + minutesPerDay})
		if w.EndMinute > 0 {
			next := ((day + 1) % 7) * minutesPerDay
			out = append(out, [2]int{next, next + w.EndMinute})
		}
	}
	return out
}

func weekdayBit(day time.Weekday) uint8 {
	return 1 << uint((int(day)+6)%7)
}

func weekdayIndex(name string) (int, bool) {
	for i, candidate := range weekdayNames {
		if candidate == name {
			return i, true
		}
	}
	return 0, false
}

func parseTwo(s string) (int, error) {
	if len(s) != 2 || s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, ErrClock
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), nil
}
