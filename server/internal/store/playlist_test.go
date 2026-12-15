package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestNamedPlaylistAssignsWeekday(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "loops.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	acc, err := st.CreateAccount(ctx, "nord@example.de", "x", "Nord", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	group, err := st.DefaultGroup(ctx, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	mediaID := newID()
	if err := st.InsertMedia(ctx, Media{
		ID: mediaID, AccountID: acc.ID, OriginalName: "mittag.png", Format: "png",
		LandscapePath: "media/x/m.png", SourceWidth: 20, SourceHeight: 10, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	mittag, err := st.CreatePlaylist(ctx, acc.ID, group.ID, "Mittag")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreatePlaylist(ctx, acc.ID, group.ID, "mittag"); !errors.Is(err, ErrPlaylistName) {
		t.Fatalf("duplicate name: %v", err)
	}
	if err := st.ReplacePlaylist(ctx, acc.ID, mittag.ID, []LoopDraft{{MediaID: mediaID, DurationSeconds: 9}}); err != nil {
		t.Fatal(err)
	}
	sch, err := st.Schedule(ctx, acc.ID, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sch.Standing.PlaylistID == "" || len(sch.Playlists) != 2 {
		t.Fatalf("playlists %+v standing %s", sch.Playlists, sch.Standing.PlaylistID)
	}
	if err := st.SetDayPlaylist(ctx, acc.ID, sch.Standing.ID, 0, mittag.ID); err != nil {
		t.Fatal(err)
	}
	sch, err = st.Schedule(ctx, acc.ID, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	rows := sch.DayLoops[DayKey(sch.Standing.ID, 0)]
	if len(rows) != 1 || rows[0].MediaID != mediaID || rows[0].DurationSeconds != 9 {
		t.Fatalf("monday %+v", rows)
	}
	if err := st.DeletePlaylist(ctx, acc.ID, group.ID, sch.Standing.PlaylistID); !errors.Is(err, ErrPlaylistKept) {
		t.Fatalf("default delete: %v", err)
	}
	if err := st.DeletePlaylist(ctx, acc.ID, group.ID, mittag.ID); err != nil {
		t.Fatal(err)
	}
	sch, err = st.Schedule(ctx, acc.ID, group.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range sch.Days {
		if day.PlanID == sch.Standing.ID && day.Weekday == 0 {
			t.Fatalf("monday still assigned %+v", day)
		}
	}
}
