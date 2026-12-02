package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"screeno/server/internal/domain"
)

func TestAdsRoundTrip(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ads.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	acc, err := st.CreateAccount(context.Background(), "nord@example.de", "x", "Nord", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.Ads(context.Background(), acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.TradeID != "" || got.BlockMode != domain.BlockOwn || len(got.Blocked) != 0 || len(got.Want) != 0 {
		t.Fatalf("default %+v", got)
	}

	want := domain.Ads{
		TradeID:   "cafe",
		BlockMode: domain.BlockCustom,
		Blocked:   []string{"bekleidung", "gastronomie"},
		Want:      []string{"kultur"},
		Exclude:   []string{"alkohol"},
	}
	if err := st.SaveAds(context.Background(), acc.ID, want); err != nil {
		t.Fatal(err)
	}
	got, err = st.Ads(context.Background(), acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}

	want = domain.Ads{TradeID: "baeckerei", BlockMode: domain.BlockNone, Blocked: []string{}, Want: []string{}, Exclude: []string{}}
	if err := st.SaveAds(context.Background(), acc.ID, want); err != nil {
		t.Fatal(err)
	}
	got, err = st.Ads(context.Background(), acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("replaced %+v", got)
	}

	if _, err := st.Ads(context.Background(), "fehlt"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := st.SaveAds(context.Background(), "fehlt", want); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}
