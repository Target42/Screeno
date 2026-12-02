package api

import (
	"errors"
	"net/http"
	"strings"

	"screeno/server/internal/domain"
	"screeno/server/internal/store"
)

type tradeGroupView struct {
	Name   string
	Trades []choice
}

type choice struct {
	ID       string
	Name     string
	Selected bool
	On       bool
}

type adsDraft struct {
	Part      string
	TradeID   string
	BlockMode string
	Blocked   map[string]bool
	Want      map[string]bool
	Exclude   map[string]bool
}

func (s *Server) saveOwnAds(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	acc, err := s.currentAccount(r)
	if err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if acc.Role != store.RoleCustomer {
		s.render(w, r, http.StatusForbidden, page{
			Kind: "message", Title: "Berechtigung", Error: "Das Gewerbe gehört zu einem Kundenkonto",
		})
		return
	}
	s.finishAds(w, r, acc, "/werbung?hinweis=werbung")
}

func (s *Server) saveCustomerAds(w http.ResponseWriter, r *http.Request) {
	if !s.acceptForm(w, r) {
		return
	}
	if _, ok := s.adminOnly(w, r); !ok {
		return
	}
	owner, ok := s.customerFromPath(w, r)
	if !ok {
		return
	}
	s.finishAds(w, r, owner, "/kunden/"+owner.ID+"/werbung?hinweis=werbung")
}

func (s *Server) finishAds(w http.ResponseWriter, r *http.Request, owner store.Account, dest string) {
	saved, err := s.store.Ads(r.Context(), owner.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.missingCustomer(w, r)
			return
		}
		s.fail(w, r, err)
		return
	}
	draft := readAdsDraft(r)
	applyAdsPart(&draft, saved)
	ads, msg := adsFromDraft(draft)
	if msg != "" {
		s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, &draft)
		return
	}
	if err := s.store.SaveAds(r.Context(), owner.ID, ads); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			s.missingCustomer(w, r)
			return
		}
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func readAdsDraft(r *http.Request) adsDraft {
	return adsDraft{
		Part:      r.FormValue("part"),
		TradeID:   r.FormValue("trade"),
		BlockMode: r.FormValue("block_mode"),
		Blocked:   flagSet(r.Form["block"]),
		Want:      flagSet(r.Form["want"]),
		Exclude:   flagSet(r.Form["exclude"]),
	}
}

// applyAdsPart hält die Teile fest, die das Fenster nicht gezeigt hat.
// Ohne Teil bleibt die Eingabe vollständig, wie sie gesendet wurde.
func applyAdsPart(draft *adsDraft, saved domain.Ads) {
	mode := saved.BlockMode
	if mode == "" {
		mode = domain.BlockOwn
	}
	switch draft.Part {
	case "trade":
		draft.BlockMode = mode
		draft.Blocked = flagSet(saved.Blocked)
		draft.Want = flagSet(saved.Want)
		draft.Exclude = flagSet(saved.Exclude)
	case "groups":
		draft.TradeID = saved.TradeID
		draft.Want = flagSet(saved.Want)
		draft.Exclude = flagSet(saved.Exclude)
	case "want":
		draft.TradeID = saved.TradeID
		draft.BlockMode = mode
		draft.Blocked = flagSet(saved.Blocked)
		draft.Exclude = flagSet(saved.Exclude)
	case "exclude":
		draft.TradeID = saved.TradeID
		draft.BlockMode = mode
		draft.Blocked = flagSet(saved.Blocked)
		draft.Want = flagSet(saved.Want)
	}
}

func adsFromDraft(draft adsDraft) (domain.Ads, string) {
	if draft.TradeID == "" {
		return domain.Ads{}, "Gewerbe fehlt"
	}
	ads, err := domain.NormalizeAds(domain.Ads{
		TradeID:   draft.TradeID,
		BlockMode: draft.BlockMode,
		Blocked:   flagKeys(draft.Blocked),
		Want:      flagKeys(draft.Want),
		Exclude:   flagKeys(draft.Exclude),
	})
	if err == nil {
		return ads, ""
	}
	switch {
	case errors.Is(err, domain.ErrAdsTrade):
		return domain.Ads{}, "Gewerbe ist unbekannt"
	case errors.Is(err, domain.ErrAdsMode):
		return domain.Ads{}, "Die Sperre ist unbekannt"
	case errors.Is(err, domain.ErrAdsGroup):
		return domain.Ads{}, "Eine Wettbewerbsgruppe ist unbekannt"
	case errors.Is(err, domain.ErrAdsGroupEmpty):
		return domain.Ads{}, "Wähle mindestens eine Gruppe oder eine andere Sperre"
	case errors.Is(err, domain.ErrAdsCategory):
		return domain.Ads{}, "Eine Kategorie ist unbekannt"
	}
	var both domain.AdsCategoryBoth
	if errors.As(err, &both) {
		name := both.ID
		if category, ok := domain.CategoryByID(both.ID); ok {
			name = category.Name
		}
		return domain.Ads{}, "Eine Kategorie ist zugleich erwünscht und ausgeschlossen: " + name
	}
	return domain.Ads{}, "Die Angabe ist ungültig"
}

func draftFromAds(ads domain.Ads) adsDraft {
	return adsDraft{
		TradeID:   ads.TradeID,
		BlockMode: ads.BlockMode,
		Blocked:   flagSet(ads.Blocked),
		Want:      flagSet(ads.Want),
		Exclude:   flagSet(ads.Exclude),
	}
}

type adsView struct {
	TradeID        string
	TradeGroups    []tradeGroupView
	BlockMode      string
	Blocks         []choice
	Wants          []choice
	Excludes       []choice
	OwnGroup       string
	BlockSummary   string
	WantSummary    string
	ExcludeSummary string
}

func newAdsView(saved domain.Ads, draft *adsDraft) adsView {
	chosen := draftFromAds(saved)
	if draft != nil {
		chosen = *draft
	}
	if chosen.BlockMode == "" {
		chosen.BlockMode = domain.BlockOwn
	}
	view := adsView{
		TradeID:   chosen.TradeID,
		BlockMode: chosen.BlockMode,
		Blocks:    make([]choice, 0, len(domain.Groups())),
		Wants:     make([]choice, 0, len(domain.Categories())),
		Excludes:  make([]choice, 0, len(domain.Categories())),
	}
	for _, group := range domain.Groups() {
		var trades []choice
		for _, trade := range domain.Trades() {
			if trade.GroupID != group.ID {
				continue
			}
			trades = append(trades, choice{ID: trade.ID, Name: trade.Name, Selected: trade.ID == chosen.TradeID})
		}
		view.TradeGroups = append(view.TradeGroups, tradeGroupView{Name: group.Name, Trades: trades})
		view.Blocks = append(view.Blocks, choice{ID: group.ID, Name: group.Name, On: chosen.Blocked[group.ID]})
	}
	if trade, ok := domain.TradeByID(chosen.TradeID); ok {
		if group, ok := domain.GroupByID(trade.GroupID); ok {
			view.OwnGroup = group.Name
		}
	}
	for _, category := range domain.Categories() {
		view.Wants = append(view.Wants, choice{ID: category.ID, Name: category.Name, On: chosen.Want[category.ID]})
		view.Excludes = append(view.Excludes, choice{ID: category.ID, Name: category.Name, On: chosen.Exclude[category.ID]})
	}
	view.BlockSummary = blockSummary(view.BlockMode, view.OwnGroup, view.Blocks)
	view.WantSummary = listSummary(view.Wants, "Alle Kategorien")
	view.ExcludeSummary = listSummary(view.Excludes, "Nichts ausgeschlossen")
	return view
}

func blockSummary(mode, own string, blocks []choice) string {
	switch mode {
	case domain.BlockNone:
		return "Keine Gruppe gesperrt"
	case domain.BlockCustom:
		return listSummary(blocks, "Keine Gruppe gewählt")
	default:
		if own != "" {
			return "Eigene Gruppe, " + own
		}
		return "Eigene Gruppe"
	}
}

func listSummary(list []choice, empty string) string {
	names := make([]string, 0, len(list))
	for _, item := range list {
		if item.On {
			names = append(names, item.Name)
		}
	}
	if len(names) == 0 {
		return empty
	}
	return strings.Join(names, ", ")
}

func flagSet(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			out[id] = true
		}
	}
	return out
}

func flagKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out
}
