package domain

import "errors"

// Wettbewerbsgruppen und Kategorien pflegt die Plattform.
// Jedes Gewerbe hängt in genau einer Gruppe. Bistro, Restaurant, Café und
// Imbiss liegen gemeinsam in der Gastronomie. Bei einem einfachen Beruf ist
// die Gruppe nur dieser Beruf. Der Katalog ist der erste Stand, kein Abschluss.

const (
	// BlockOwn sperrt die Wettbewerbsgruppe des eigenen Gewerbes.
	BlockOwn = "own"
	// BlockNone sperrt keine Wettbewerbsgruppe.
	BlockNone = "none"
	// BlockCustom sperrt die Gruppen, die der Kunde nennt.
	BlockCustom = "custom"
)

var (
	// ErrAdsTrade heißt, das Gewerbe fehlt im Katalog.
	ErrAdsTrade = errors.New("ads trade")
	// ErrAdsMode heißt, die Art der Sperre ist unbekannt.
	ErrAdsMode = errors.New("ads mode")
	// ErrAdsGroup heißt, eine genannte Gruppe fehlt im Katalog.
	ErrAdsGroup = errors.New("ads group")
	// ErrAdsGroupEmpty heißt, die eigene Liste enthält keine Gruppe.
	ErrAdsGroupEmpty = errors.New("ads group empty")
	// ErrAdsCategory heißt, eine genannte Kategorie fehlt im Katalog.
	ErrAdsCategory = errors.New("ads category")
)

// AdsCategoryBoth heißt, dieselbe Kategorie ist erwünscht und ausgeschlossen.
type AdsCategoryBoth struct {
	ID string
}

func (e AdsCategoryBoth) Error() string { return "ads category both" }

// Group ist eine Wettbewerbsgruppe. Gesperrt wird immer die ganze Gruppe.
type Group struct {
	ID   string
	Name string
}

// Trade ist ein Gewerbe und zeigt auf seine Wettbewerbsgruppe.
type Trade struct {
	ID      string
	Name    string
	GroupID string
}

// Category verfeinert die Sperre. Ohne Angabe des Kunden schränkt sie nicht ein.
type Category struct {
	ID   string
	Name string
}

// Ads ist die Wahl eines Kunden: Gewerbe, gesperrte Gruppen und Kategorien.
type Ads struct {
	TradeID   string
	BlockMode string
	Blocked   []string
	Want      []string
	Exclude   []string
}

var groups = []Group{
	{ID: "gastronomie", Name: "Gastronomie"},
	{ID: "baeckerei", Name: "Bäckerei"},
	{ID: "metzgerei", Name: "Metzgerei"},
	{ID: "lebensmittel", Name: "Lebensmittel"},
	{ID: "bekleidung", Name: "Bekleidung"},
	{ID: "drogerie", Name: "Drogerie"},
	{ID: "blumen", Name: "Blumen"},
	{ID: "apotheke", Name: "Apotheke"},
	{ID: "arzt", Name: "Arztpraxis"},
	{ID: "zahnarzt", Name: "Zahnarzt"},
	{ID: "physio", Name: "Physiotherapie"},
	{ID: "friseur", Name: "Friseur"},
	{ID: "kosmetik", Name: "Kosmetik"},
	{ID: "hotel", Name: "Unterkunft"},
	{ID: "elektriker", Name: "Elektro"},
	{ID: "sanitaer", Name: "Sanitär"},
	{ID: "maler", Name: "Maler"},
	{ID: "sonstiges", Name: "Sonstiges"},
}

var trades = []Trade{
	{ID: "bistro", Name: "Bistro", GroupID: "gastronomie"},
	{ID: "restaurant", Name: "Restaurant", GroupID: "gastronomie"},
	{ID: "cafe", Name: "Café", GroupID: "gastronomie"},
	{ID: "imbiss", Name: "Imbiss", GroupID: "gastronomie"},
	{ID: "baeckerei", Name: "Bäckerei", GroupID: "baeckerei"},
	{ID: "metzgerei", Name: "Metzgerei", GroupID: "metzgerei"},
	{ID: "lebensmittelmarkt", Name: "Lebensmittelmarkt", GroupID: "lebensmittel"},
	{ID: "bekleidung", Name: "Bekleidung", GroupID: "bekleidung"},
	{ID: "drogerie", Name: "Drogerie", GroupID: "drogerie"},
	{ID: "blumen", Name: "Blumengeschäft", GroupID: "blumen"},
	{ID: "apotheke", Name: "Apotheke", GroupID: "apotheke"},
	{ID: "arzt", Name: "Arztpraxis", GroupID: "arzt"},
	{ID: "zahnarzt", Name: "Zahnarztpraxis", GroupID: "zahnarzt"},
	{ID: "physio", Name: "Physiotherapie", GroupID: "physio"},
	{ID: "friseur", Name: "Friseur", GroupID: "friseur"},
	{ID: "kosmetik", Name: "Kosmetikstudio", GroupID: "kosmetik"},
	{ID: "hotel", Name: "Hotel", GroupID: "hotel"},
	{ID: "pension", Name: "Pension", GroupID: "hotel"},
	{ID: "elektriker", Name: "Elektriker", GroupID: "elektriker"},
	{ID: "sanitaer", Name: "Sanitär", GroupID: "sanitaer"},
	{ID: "maler", Name: "Maler", GroupID: "maler"},
	{ID: "sonstiges", Name: "Sonstiges", GroupID: "sonstiges"},
}

var categories = []Category{
	{ID: "essen", Name: "Essen und Trinken"},
	{ID: "mode", Name: "Mode"},
	{ID: "gesundheit", Name: "Gesundheit"},
	{ID: "pflege", Name: "Körperpflege"},
	{ID: "wohnen", Name: "Haus und Wohnen"},
	{ID: "garten", Name: "Garten"},
	{ID: "mobilitaet", Name: "Mobilität"},
	{ID: "freizeit", Name: "Freizeit"},
	{ID: "kultur", Name: "Kultur und Veranstaltungen"},
	{ID: "bildung", Name: "Bildung"},
	{ID: "dienstleistung", Name: "Dienstleistungen"},
	{ID: "immobilien", Name: "Immobilien"},
	{ID: "finanzen", Name: "Finanzen"},
	{ID: "alkohol", Name: "Alkohol"},
	{ID: "tabak", Name: "Tabak"},
	{ID: "gluecksspiel", Name: "Glücksspiel"},
}

// Groups liefert die Wettbewerbsgruppen in Katalogreihenfolge.
func Groups() []Group { return groups }

// Trades liefert die Gewerbe in Katalogreihenfolge.
func Trades() []Trade { return trades }

// Categories liefert die Kategorien in Katalogreihenfolge.
func Categories() []Category { return categories }

// TradeByID sucht ein Gewerbe.
func TradeByID(id string) (Trade, bool) {
	for _, trade := range trades {
		if trade.ID == id {
			return trade, true
		}
	}
	return Trade{}, false
}

// GroupByID sucht eine Wettbewerbsgruppe.
func GroupByID(id string) (Group, bool) {
	for _, group := range groups {
		if group.ID == id {
			return group, true
		}
	}
	return Group{}, false
}

// CategoryByID sucht eine Kategorie.
func CategoryByID(id string) (Category, bool) {
	for _, category := range categories {
		if category.ID == id {
			return category, true
		}
	}
	return Category{}, false
}

// NormalizeAds prüft die Wahl und bringt sie in Katalogreihenfolge.
// Bei der Sperre der eigenen Gruppe oder bei keiner Sperre bleibt die Gruppenliste leer.
func NormalizeAds(in Ads) (Ads, error) {
	trade, ok := TradeByID(in.TradeID)
	if !ok {
		return Ads{}, ErrAdsTrade
	}
	switch in.BlockMode {
	case BlockOwn, BlockNone, BlockCustom:
	default:
		return Ads{}, ErrAdsMode
	}
	var blocked []string
	if in.BlockMode == BlockCustom {
		picked, err := pick(in.Blocked, groupIDs(), func(id string) bool {
			_, ok := GroupByID(id)
			return ok
		})
		if err != nil {
			return Ads{}, ErrAdsGroup
		}
		if len(picked) == 0 {
			return Ads{}, ErrAdsGroupEmpty
		}
		blocked = picked
	}
	want, err := pick(in.Want, categoryIDs(), func(id string) bool {
		_, ok := CategoryByID(id)
		return ok
	})
	if err != nil {
		return Ads{}, ErrAdsCategory
	}
	exclude, err := pick(in.Exclude, categoryIDs(), func(id string) bool {
		_, ok := CategoryByID(id)
		return ok
	})
	if err != nil {
		return Ads{}, ErrAdsCategory
	}
	for _, id := range want {
		if contains(exclude, id) {
			return Ads{}, AdsCategoryBoth{ID: id}
		}
	}
	return Ads{
		TradeID:   trade.ID,
		BlockMode: in.BlockMode,
		Blocked:   blocked,
		Want:      want,
		Exclude:   exclude,
	}, nil
}

// BlockedGroups sind die Wettbewerbsgruppen, deren Werbung nicht läuft.
func (a Ads) BlockedGroups() []string {
	if a.BlockMode == BlockNone {
		return nil
	}
	if a.BlockMode == BlockCustom {
		return a.Blocked
	}
	trade, ok := TradeByID(a.TradeID)
	if !ok {
		return nil
	}
	return []string{trade.GroupID}
}

// Allows berichtet, ob ein öffentlicher Spot auf den Displays dieses Kunden laufen darf.
// Die Gruppe muss frei sein. Ein Ausschluss gilt immer. Ist mindestens eine Kategorie
// erwünscht, muss der Spot dazu gehören. Ohne Wunsch und ohne Ausschluss bleibt die Kategorie offen.
func (a Ads) Allows(spotGroup, spotCategory string) bool {
	for _, id := range a.BlockedGroups() {
		if id == spotGroup {
			return false
		}
	}
	for _, id := range a.Exclude {
		if id == spotCategory {
			return false
		}
	}
	if len(a.Want) == 0 {
		return true
	}
	return contains(a.Want, spotCategory)
}

func groupIDs() []string {
	out := make([]string, len(groups))
	for i, group := range groups {
		out[i] = group.ID
	}
	return out
}

func categoryIDs() []string {
	out := make([]string, len(categories))
	for i, category := range categories {
		out[i] = category.ID
	}
	return out
}

func pick(ids, order []string, known func(string) bool) ([]string, error) {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if !known(id) {
			return nil, errors.New("unknown")
		}
		set[id] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for _, id := range order {
		if _, ok := set[id]; ok {
			out = append(out, id)
		}
	}
	return out, nil
}

func contains(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
