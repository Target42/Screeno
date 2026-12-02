package schedule

import (
	"errors"
	"testing"
	"time"
)

func TestParseAndNormalize(t *testing.T) {
	days, err := ParseWeekdays([]string{"wed", "mon", "wed"})
	if !errors.Is(err, ErrWeekday) {
		t.Fatalf("duplicate: %v", err)
	}
	days, err = ParseWeekdays([]string{"Mon", "wed"})
	if err != nil {
		t.Fatal(err)
	}
	if got := FormatWeekdays(days); len(got) != 2 || got[0] != "mon" || got[1] != "wed" {
		t.Fatalf("days %v", got)
	}
	if _, err := ParseWeekdays(nil); !errors.Is(err, ErrWeekday) {
		t.Fatalf("empty: %v", err)
	}
	if _, err := ParseClock("9:00"); !errors.Is(err, ErrClock) {
		t.Fatal(err)
	}
	if _, err := ParseClock("24:01"); !errors.Is(err, ErrClock) {
		t.Fatal(err)
	}
	end, err := ParseClock("24:00")
	if err != nil || end != 1440 {
		t.Fatalf("24:00 -> %d %v", end, err)
	}
	start, end, err := Normalize(22*60, 0)
	if err != nil || start != 22*60 || end != 1440 {
		t.Fatalf("midnight end %d %d %v", start, end, err)
	}
	if FormatClock(end) != "24:00" {
		t.Fatal(FormatClock(end))
	}
	if _, _, err := Normalize(10*60, 10*60); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty: %v", err)
	}
}

func TestActiveAndOvernight(t *testing.T) {
	wed := time.Date(2026, 11, 25, 12, 0, 0, 0, Berlin())
	if wed.Weekday() != time.Wednesday {
		t.Fatalf("fixture is %s", wed.Weekday())
	}
	days := mustDays(t, "mon", "tue", "wed", "thu", "fri")
	work := Window{ID: "arbeit", Weekdays: days, StartMinute: 9 * 60, EndMinute: 18 * 60}
	lunch := Window{ID: "mittag", Weekdays: mustDays(t, "wed"), StartMinute: 12 * 60, EndMinute: 13 * 60}

	if id, ok := Active([]Window{work}, wed, Berlin()); !ok || id != "arbeit" {
		t.Fatalf("noon %q %v", id, ok)
	}
	if _, ok := Active([]Window{work}, wed.Add(-4*time.Hour), Berlin()); ok {
		t.Fatal("08:00 should miss a window that starts at 09:00")
	}
	if _, ok := Active([]Window{work}, wed.Add(6*time.Hour), Berlin()); ok {
		t.Fatal("18:00 is the exclusive end")
	}
	sat := wed.AddDate(0, 0, 3)
	if sat.Weekday() != time.Saturday {
		t.Fatal(sat.Weekday())
	}
	if _, ok := Active([]Window{work}, sat, Berlin()); ok {
		t.Fatal("saturday should miss weekdays")
	}
	if id, ok := Active([]Window{work, lunch}, wed, Berlin()); !ok || id != "arbeit" {
		t.Fatalf("tie keeps the smaller id, got %q", id)
	}

	night := Window{ID: "nacht", Weekdays: mustDays(t, "wed"), StartMinute: 22 * 60, EndMinute: 6 * 60}
	if _, ok := Active([]Window{night}, wed.Add(11*time.Hour+30*time.Minute), Berlin()); !ok {
		t.Fatal("wednesday 23:30")
	}
	thuMorning := time.Date(2026, 11, 26, 5, 0, 0, 0, Berlin())
	if id, ok := Active([]Window{night}, thuMorning, Berlin()); !ok || id != "nacht" {
		t.Fatalf("thursday 05:00 belongs to wednesday night, %q %v", id, ok)
	}
	if _, ok := Active([]Window{night}, time.Date(2026, 11, 26, 6, 0, 0, 0, Berlin()), Berlin()); ok {
		t.Fatal("thursday 06:00 is the exclusive end")
	}
	if _, ok := Active([]Window{night}, time.Date(2026, 11, 26, 23, 0, 0, 0, Berlin()), Berlin()); ok {
		t.Fatal("thursday night was not selected")
	}
}

func TestOverlaps(t *testing.T) {
	monFri := mustDays(t, "mon", "tue", "wed", "thu", "fri")
	work := Window{Weekdays: monFri, StartMinute: 9 * 60, EndMinute: 18 * 60}
	touch := Window{Weekdays: mustDays(t, "wed"), StartMinute: 18 * 60, EndMinute: 20 * 60}
	if Overlaps(work, touch) {
		t.Fatal("18:00 may start the next window")
	}
	clash := Window{Weekdays: mustDays(t, "wed"), StartMinute: 17 * 60, EndMinute: 19 * 60}
	if !Overlaps(work, clash) {
		t.Fatal("17:00 overlaps the work window")
	}
	otherDay := Window{Weekdays: mustDays(t, "sat"), StartMinute: 9 * 60, EndMinute: 18 * 60}
	if Overlaps(work, otherDay) {
		t.Fatal("saturday does not meet weekdays")
	}

	fridayNight := Window{Weekdays: mustDays(t, "fri"), StartMinute: 22 * 60, EndMinute: 6 * 60}
	saturdayEarly := Window{Weekdays: mustDays(t, "sat"), StartMinute: 5 * 60, EndMinute: 7 * 60}
	if !Overlaps(fridayNight, saturdayEarly) {
		t.Fatal("friday night still runs saturday morning")
	}
	saturdayAfter := Window{Weekdays: mustDays(t, "sat"), StartMinute: 6 * 60, EndMinute: 8 * 60}
	if Overlaps(fridayNight, saturdayAfter) {
		t.Fatal("06:00 is free again")
	}
	sundayNight := Window{Weekdays: mustDays(t, "sun"), StartMinute: 22 * 60, EndMinute: 6 * 60}
	mondayEarly := Window{Weekdays: mustDays(t, "mon"), StartMinute: 5 * 60, EndMinute: 7 * 60}
	if !Overlaps(sundayNight, mondayEarly) {
		t.Fatal("sunday night runs into monday")
	}
}

func mustDays(t *testing.T, names ...string) uint8 {
	t.Helper()
	bits, err := ParseWeekdays(names)
	if err != nil {
		t.Fatal(err)
	}
	return bits
}
