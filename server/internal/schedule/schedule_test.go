package schedule

import (
	"errors"
	"testing"
	"time"
)

func TestParseClockAndDates(t *testing.T) {
	day, err := ParseWeekday("Wed")
	if err != nil || day != 2 {
		t.Fatalf("wed %d %v", day, err)
	}
	if _, err := ParseWeekday("monday"); !errors.Is(err, ErrWeekday) {
		t.Fatalf("name: %v", err)
	}
	if _, err := ParseMode("previous"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseMode("unset"); !errors.Is(err, ErrMode) {
		t.Fatalf("mode: %v", err)
	}
	if _, err := ParseClock("9:00"); !errors.Is(err, ErrClock) {
		t.Fatal(err)
	}
	end, err := ParseClock("24:00")
	if err != nil || end != 1440 {
		t.Fatalf("24:00 -> %d %v", end, err)
	}
	start, end, err := Normalize(22*60, 0)
	if err != nil || start != 22*60 || end != 1440 || FormatClock(end) != "24:00" {
		t.Fatalf("midnight end %d %d %v", start, end, err)
	}
	if _, _, err := Normalize(10*60, 10*60); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty: %v", err)
	}
	if _, _, err := Normalize(22*60, 6*60); !errors.Is(err, ErrSameDay) {
		t.Fatalf("overnight: %v", err)
	}
	from, to, err := DateRange("2026-12-01", "2026-12-14")
	if err != nil || FormatDate(from) != "2026-12-01" || FormatDate(to) != "2026-12-14" {
		t.Fatalf("range %v %v %v", from, to, err)
	}
	if _, _, err := DateRange("2026-12-14", "2026-12-01"); !errors.Is(err, ErrDate) {
		t.Fatalf("inverted: %v", err)
	}
	if _, err := ParseDate("2026-13-01"); !errors.Is(err, ErrDate) {
		t.Fatalf("month: %v", err)
	}
}

func TestResolvePreviousDay(t *testing.T) {
	var days [7]Day
	days[0] = Day{Mode: ModeOwn, Windows: []Window{{ID: "mittag", StartMinute: 11 * 60, EndMinute: 13 * 60}}}
	days[1] = Day{Mode: ModePrevious}
	days[2] = Day{Mode: ModePrevious}
	days[4] = Day{Mode: ModeOwn}
	days[5] = Day{Mode: ModePrevious}

	got, from := Resolve(days)
	if from[1] != 0 || from[2] != 0 || from[5] != 4 || from[3] != -1 {
		t.Fatalf("sources %v", from)
	}
	if got[1].Mode != ModeOwn || len(got[1].Windows) != 1 || got[1].Windows[0].ID != "mittag" {
		t.Fatalf("tuesday %+v", got[1])
	}
	if got[2].Mode != ModeOwn || len(got[2].Windows) != 1 {
		t.Fatalf("wednesday should follow tuesday back to monday, %+v", got[2])
	}
	if got[3].Mode != ModeUnset {
		t.Fatalf("thursday stays empty, %+v", got[3])
	}
	if got[5].Mode != ModeOwn || len(got[5].Windows) != 0 {
		t.Fatalf("saturday follows friday, %+v", got[5])
	}
	if got[6].Mode != ModeUnset {
		t.Fatalf("sunday was not set, %+v", got[6])
	}

	var circle [7]Day
	for i := range circle {
		circle[i].Mode = ModePrevious
	}
	got, _ = Resolve(circle)
	for i, day := range got {
		if day.Mode != ModeUnset {
			t.Fatalf("day %d leaked out of a circle: %+v", i, day)
		}
	}

	var onlySunday [7]Day
	onlySunday[0] = Day{Mode: ModeOwn}
	onlySunday[6] = Day{Mode: ModePrevious}
	got, _ = Resolve(onlySunday)
	if got[6].Mode != ModeUnset {
		t.Fatalf("sunday follows the empty saturday, %+v", got[6])
	}

	var back [7]Day
	back[0] = Day{Mode: ModeOwn, Windows: []Window{{ID: "mittag"}}}
	for i := 1; i < 7; i++ {
		back[i].Mode = ModePrevious
	}
	got, from = Resolve(back)
	if from[6] != 0 || got[6].Mode != ModeOwn || len(got[6].Windows) != 1 {
		t.Fatalf("sunday walks back to monday, %+v %d", got[6], from[6])
	}
}

func TestActiveWindow(t *testing.T) {
	lunch := Window{ID: "mittag", StartMinute: 11 * 60, EndMinute: 13 * 60}
	evening := Window{ID: "abend", StartMinute: 18 * 60, EndMinute: 20 * 60}
	if id, ok := ActiveWindow([]Window{lunch, evening}, 12*60); !ok || id != "mittag" {
		t.Fatalf("noon %q %v", id, ok)
	}
	if _, ok := ActiveWindow([]Window{lunch}, 13*60); ok {
		t.Fatal("13:00 is the exclusive end")
	}
	if _, ok := ActiveWindow([]Window{lunch}, 10*60+59); ok {
		t.Fatal("10:59 is before the window")
	}
	if Overlaps(lunch, Window{StartMinute: 13 * 60, EndMinute: 14 * 60}) {
		t.Fatal("13:00 may start the next window")
	}
	if !Overlaps(lunch, Window{StartMinute: 12*60 + 30, EndMinute: 14 * 60}) {
		t.Fatal("12:30 overlaps lunch")
	}
}

func TestPickPeriod(t *testing.T) {
	long := Period{ID: "advent", Start: mustDate(t, "2026-12-01"), End: mustDate(t, "2026-12-24")}
	short := Period{ID: "nikolaus", Start: mustDate(t, "2026-12-06"), End: mustDate(t, "2026-12-06")}
	later := Period{ID: "markt", Start: mustDate(t, "2026-12-10"), End: mustDate(t, "2026-12-23")}
	same := Period{ID: "zweite", Start: mustDate(t, "2026-12-10"), End: mustDate(t, "2026-12-23")}

	if id, ok := PickPeriod([]Period{long, short}, mustDate(t, "2026-12-06")); !ok || id != "nikolaus" {
		t.Fatalf("shorter wins, %q %v", id, ok)
	}
	if id, ok := PickPeriod([]Period{long}, mustDate(t, "2026-12-01")); !ok || id != "advent" {
		t.Fatalf("first day belongs, %q %v", id, ok)
	}
	if id, ok := PickPeriod([]Period{long}, mustDate(t, "2026-12-24")); !ok || id != "advent" {
		t.Fatalf("last day belongs, %q %v", id, ok)
	}
	if _, ok := PickPeriod([]Period{long}, mustDate(t, "2026-11-30")); ok {
		t.Fatal("the day before is outside")
	}
	if id, ok := PickPeriod([]Period{long, later}, mustDate(t, "2026-12-12")); !ok || id != "markt" {
		t.Fatalf("equal length keeps the later start, %q", id)
	}
	if id, ok := PickPeriod([]Period{same, later}, mustDate(t, "2026-12-12")); !ok || id != "markt" {
		t.Fatalf("equal range keeps the smaller id, %q", id)
	}
}

func TestCivilClock(t *testing.T) {
	loc := Berlin()
	at := time.Date(2026, 11, 25, 12, 30, 0, 0, loc)
	if at.Weekday() != time.Wednesday {
		t.Fatalf("fixture is %s", at.Weekday())
	}
	if WeekdayIndex(at, loc) != 2 || MinuteOf(at, loc) != 12*60+30 {
		t.Fatalf("index %d minute %d", WeekdayIndex(at, loc), MinuteOf(at, loc))
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	if FormatDate(Civil(at, ny)) != "2026-11-25" || MinuteOf(at, ny) != 6*60+30 {
		t.Fatalf("new york %s %d", FormatDate(Civil(at, ny)), MinuteOf(at, ny))
	}
}

func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	day, err := ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return day
}
