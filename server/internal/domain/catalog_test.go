package domain

import (
	"errors"
	"testing"
)

func TestCatalogTradesBelongToOneGroup(t *testing.T) {
	seenTrade := map[string]bool{}
	seenGroup := map[string]int{}
	for _, group := range Groups() {
		if seenGroup[group.ID] > 0 || group.ID == "" || group.Name == "" {
			t.Fatalf("group %+v", group)
		}
		seenGroup[group.ID] = 0
	}
	for _, trade := range Trades() {
		if seenTrade[trade.ID] || trade.Name == "" {
			t.Fatalf("trade %+v", trade)
		}
		seenTrade[trade.ID] = true
		if _, ok := GroupByID(trade.GroupID); !ok {
			t.Fatalf("trade %s group %s", trade.ID, trade.GroupID)
		}
		seenGroup[trade.GroupID]++
	}
	for id, n := range seenGroup {
		if n == 0 {
			t.Fatalf("group %s has no trade", id)
		}
	}
	cafe, ok := TradeByID("cafe")
	if !ok || cafe.GroupID != "gastronomie" {
		t.Fatalf("cafe %+v", cafe)
	}
	imbiss, _ := TradeByID("imbiss")
	if imbiss.GroupID != cafe.GroupID {
		t.Fatal("imbiss and cafe differ")
	}
	electrician, _ := TradeByID("elektriker")
	if electrician.GroupID == cafe.GroupID || electrician.GroupID != "elektriker" {
		t.Fatalf("elektriker %+v", electrician)
	}
	seenCategory := map[string]bool{}
	for _, category := range Categories() {
		if seenCategory[category.ID] || category.Name == "" {
			t.Fatalf("category %+v", category)
		}
		seenCategory[category.ID] = true
	}
}

func TestNormalizeAdsUsesTheCatalog(t *testing.T) {
	got, err := NormalizeAds(Ads{
		TradeID:   "cafe",
		BlockMode: BlockCustom,
		Blocked:   []string{"bekleidung", "bekleidung", "gastronomie"},
		Want:      []string{"kultur"},
		Exclude:   []string{"alkohol", "tabak"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.TradeID != "cafe" || got.BlockMode != BlockCustom {
		t.Fatalf("%+v", got)
	}
	if join(got.Blocked) != "gastronomie,bekleidung" {
		t.Fatalf("blocked %v", got.Blocked)
	}
	if join(got.Want) != "kultur" || join(got.Exclude) != "alkohol,tabak" {
		t.Fatalf("categories %+v", got)
	}

	own, err := NormalizeAds(Ads{TradeID: "cafe", BlockMode: BlockOwn, Blocked: []string{"bekleidung"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(own.Blocked) != 0 || join(own.BlockedGroups()) != "gastronomie" {
		t.Fatalf("own %+v groups %v", own, own.BlockedGroups())
	}

	none, err := NormalizeAds(Ads{TradeID: "cafe", BlockMode: BlockNone})
	if err != nil {
		t.Fatal(err)
	}
	if none.BlockedGroups() != nil {
		t.Fatalf("none %v", none.BlockedGroups())
	}

	if _, err := NormalizeAds(Ads{BlockMode: BlockOwn}); !errors.Is(err, ErrAdsTrade) {
		t.Fatal(err)
	}
	if _, err := NormalizeAds(Ads{TradeID: "cafe", BlockMode: "anders"}); !errors.Is(err, ErrAdsMode) {
		t.Fatal(err)
	}
	if _, err := NormalizeAds(Ads{TradeID: "cafe", BlockMode: BlockCustom}); !errors.Is(err, ErrAdsGroupEmpty) {
		t.Fatal(err)
	}
	if _, err := NormalizeAds(Ads{TradeID: "cafe", BlockMode: BlockCustom, Blocked: []string{"fremd"}}); !errors.Is(err, ErrAdsGroup) {
		t.Fatal(err)
	}
	_, err = NormalizeAds(Ads{
		TradeID: "cafe", BlockMode: BlockOwn, Want: []string{"alkohol"}, Exclude: []string{"alkohol"},
	})
	var both AdsCategoryBoth
	if !errors.As(err, &both) || both.ID != "alkohol" {
		t.Fatal(err)
	}
}

func TestAdsAllowsAPublicSpot(t *testing.T) {
	cafe, err := NormalizeAds(Ads{TradeID: "cafe", BlockMode: BlockOwn})
	if err != nil {
		t.Fatal(err)
	}
	if cafe.Allows("gastronomie", "essen") {
		t.Fatal("own group ran")
	}
	if !cafe.Allows("baeckerei", "essen") {
		t.Fatal("bakery blocked")
	}

	picky, err := NormalizeAds(Ads{
		TradeID:   "cafe",
		BlockMode: BlockNone,
		Want:      []string{"kultur"},
		Exclude:   []string{"alkohol"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !picky.Allows("gastronomie", "kultur") {
		t.Fatal("kultur blocked")
	}
	if picky.Allows("gastronomie", "essen") {
		t.Fatal("essen passed the wish list")
	}
	if picky.Allows("gastronomie", "alkohol") {
		t.Fatal("alkohol passed")
	}

	open, err := NormalizeAds(Ads{TradeID: "cafe", BlockMode: BlockNone, Exclude: []string{"alkohol"}})
	if err != nil {
		t.Fatal(err)
	}
	if !open.Allows("gastronomie", "essen") || open.Allows("baeckerei", "alkohol") {
		t.Fatal("exclude only")
	}
}

func join(ids []string) string {
	out := ""
	for i, id := range ids {
		if i > 0 {
			out += ","
		}
		out += id
	}
	return out
}
