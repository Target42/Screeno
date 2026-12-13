// Package schedule löst den Wochenplan einer Gruppe auf.
//
// Ein Wochentag ist leer, eine eigene Schleife oder „Wie Vortag“.
// „Wie Vortag“ übernimmt Schleife und Uhrzeiten vom vorherigen Tag.
// Die Kette läuft zurück, bis ein Tag eine eigene Schleife hat.
// Zeigen alle sieben nur auf den Vortag, bleibt die Standard-Schleife.
//
// Eine Uhrzeit gehört zu einem Tag mit eigener Schleife. Sie beginnt und
// endet am selben Tag, von einschließlich Start bis ausschließlich Ende.
// 22:00–00:00 endet um Mitternacht und wird als 22:00–24:00 gespeichert.
//
// Ein Zeitraum hat eigene Daten, eigene Standard-Schleife und eigene Tage.
// Erster und letzter Tag gehören dazu. Liegen zwei Zeiträume auf einem Tag,
// gilt der kürzere. Sind beide gleich lang, gilt der mit dem späteren Anfang.
// Sind Anfang und Länge gleich, gilt die kleinere ID.
//
// Die Uhr ist Europe/Berlin, bis ein Standort eine andere Zone liefert.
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

const (
	// ModeUnset lässt an diesem Tag die Standard-Schleife des Plans laufen.
	ModeUnset = ""
	// ModeOwn gibt dem Tag eine eigene Schleife und eigene Uhrzeiten.
	ModeOwn = "own"
	// ModePrevious übernimmt den ganzen vorherigen Wochentag.
	ModePrevious = "previous"
)

var (
	// ErrWeekday meint einen fehlenden oder unbekannten Wochentag.
	ErrWeekday = errors.New("schedule: weekday")
	// ErrMode meint eine andere Angabe als own oder previous.
	ErrMode = errors.New("schedule: mode")
	// ErrClock meint eine Uhrzeit, die nicht HH:MM ist. 24:00 ist nur als Ende erlaubt.
	ErrClock = errors.New("schedule: clock")
	// ErrEmpty meint Start und Ende auf derselben Minute.
	ErrEmpty = errors.New("schedule: empty")
	// ErrSameDay meint ein Fenster, das über Mitternacht geht.
	ErrSameDay = errors.New("schedule: same day")
	// ErrDate meint ein Datum, das nicht JJJJ-MM-TT ist, oder ein Ende vor dem Anfang.
	ErrDate = errors.New("schedule: date")
)

var weekdayNames = [7]string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

var berlin = func() *time.Location {
	loc, err := time.LoadLocation(domain.DefaultTimezone)
	if err != nil {
		panic(err)
	}
	return loc
}()

// Berlin ist die Zone, in der Zeiten gelten, solange das Display keinen Standort hat.
func Berlin() *time.Location { return berlin }

// Window ist eine Uhrzeit an einem Tag.
type Window struct {
	ID          string
	StartMinute int
	EndMinute   int
}

// Day ist die Angabe eines Wochentags, bevor „Wie Vortag“ aufgelöst ist.
type Day struct {
	Mode    string
	Windows []Window
}

// Period ist ein Zeitraum. Start und End sind Kalendertage, beide inklusive.
type Period struct {
	ID    string
	Start time.Time
	End   time.Time
}

// ParseWeekday liest mon…sun. 0 ist Montag, 6 ist Sonntag.
func ParseWeekday(name string) (int, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	day, ok := weekdayIndex(name)
	if !ok {
		return 0, ErrWeekday
	}
	return day, nil
}

// WeekdayName liefert mon…sun.
func WeekdayName(day int) (string, bool) {
	if day < 0 || day > 6 {
		return "", false
	}
	return weekdayNames[day], true
}

// ParseMode liest own oder previous.
func ParseMode(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ModeOwn:
		return ModeOwn, nil
	case ModePrevious:
		return ModePrevious, nil
	default:
		return "", ErrMode
	}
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

// Normalize macht aus 22:00–00:00 ein Ende um Mitternacht.
// Ein Fenster, das über Mitternacht geht, lehnt es ab.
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
	if start > end {
		return 0, 0, ErrSameDay
	}
	return start, end, nil
}

// ParseDate liest JJJJ-MM-TT als Kalendertag.
func ParseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	day, err := time.Parse("2006-01-02", s)
	if err != nil || day.Format("2006-01-02") != s {
		return time.Time{}, ErrDate
	}
	return day, nil
}

// FormatDate schreibt JJJJ-MM-TT.
func FormatDate(day time.Time) string {
	return day.Format("2006-01-02")
}

// DateRange prüft Anfang und Ende. Beide Tage gehören dazu.
func DateRange(start, end string) (time.Time, time.Time, error) {
	from, err := ParseDate(start)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	to, err := ParseDate(end)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, ErrDate
	}
	return from, to, nil
}

// Resolve löst „Wie Vortag“ auf. Das Ergebnis hat nur noch eigene Tage und leere Tage.
// Uhrzeiten werden vom Tag mit der eigenen Schleife mitgenommen.
// Der zweite Wert nennt für jeden Tag den Wochentag, von dem die Schleife stammt, oder -1.
func Resolve(days [7]Day) ([7]Day, [7]int) {
	var out [7]Day
	from := [7]int{-1, -1, -1, -1, -1, -1, -1}
	for i := 0; i < 7; i++ {
		seen := [7]bool{}
		j := i
		for days[j].Mode == ModePrevious {
			if seen[j] {
				j = -1
				break
			}
			seen[j] = true
			j = (j + 6) % 7
		}
		if j < 0 || days[j].Mode != ModeOwn {
			continue
		}
		out[i] = days[j]
		out[i].Mode = ModeOwn
		from[i] = j
	}
	return out, from
}

// ActiveWindow liefert die ID der Uhrzeit, die diese Minute einschließt.
// Treffen mehrere zu, gewinnt die kleinste ID.
func ActiveWindow(windows []Window, minute int) (string, bool) {
	chosen := ""
	for _, w := range windows {
		if minute < w.StartMinute || minute >= w.EndMinute {
			continue
		}
		if chosen == "" || w.ID < chosen {
			chosen = w.ID
		}
	}
	return chosen, chosen != ""
}

// Overlaps meldet, ob zwei Uhrzeiten desselben Tages gleichzeitig gelten.
func Overlaps(a, b Window) bool {
	return a.StartMinute < b.EndMinute && b.StartMinute < a.EndMinute
}

// PickPeriod wählt den Zeitraum, der an diesem Kalendertag gilt.
func PickPeriod(periods []Period, day time.Time) (string, bool) {
	day = dateOnly(day)
	best := -1
	for i := range periods {
		if !coversDay(periods[i], day) {
			continue
		}
		if best < 0 || earlierChoice(periods[i], periods[best]) {
			best = i
		}
	}
	if best < 0 {
		return "", false
	}
	return periods[best].ID, true
}

// Civil ist der Kalendertag von t in der Zone, ohne Uhrzeit.
func Civil(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = berlin
	}
	year, month, day := t.In(loc).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// MinuteOf ist die Minute seit Mitternacht in der Zone.
func MinuteOf(t time.Time, loc *time.Location) int {
	if loc == nil {
		loc = berlin
	}
	local := t.In(loc)
	return local.Hour()*60 + local.Minute()
}

// WeekdayIndex liefert 0 für Montag bis 6 für Sonntag, in der Zone.
func WeekdayIndex(t time.Time, loc *time.Location) int {
	if loc == nil {
		loc = berlin
	}
	return (int(t.In(loc).Weekday()) + 6) % 7
}

func earlierChoice(a, b Period) bool {
	la, lb := length(a), length(b)
	if la != lb {
		return la < lb
	}
	if !dateOnly(a.Start).Equal(dateOnly(b.Start)) {
		return dateOnly(a.Start).After(dateOnly(b.Start))
	}
	return a.ID < b.ID
}

func coversDay(p Period, day time.Time) bool {
	start, end := dateOnly(p.Start), dateOnly(p.End)
	return !day.Before(start) && !day.After(end)
}

func length(p Period) int {
	return int(dateOnly(p.End).Sub(dateOnly(p.Start)).Hours()/24) + 1
}

func dateOnly(t time.Time) time.Time {
	year, month, day := t.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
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
