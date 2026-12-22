package api

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"screeno/server/internal/store"
)

type mapPin struct {
	Title string
	Lat   string
	Lon   string
}

func accountTitle(acc store.Account) string {
	if title := strings.TrimSpace(acc.Title); title != "" {
		return title
	}
	return acc.Name
}

func cleanTitle(raw string) (string, string) {
	title := strings.Join(strings.Fields(raw), " ")
	if title == "" || utf8.RuneCountInString(title) > 120 {
		return "", "Titel fehlt oder ist zu lang"
	}
	return title, ""
}

func (s *Server) publicMap(w http.ResponseWriter, r *http.Request) {
	pins, err := s.companyPins(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, page{Kind: "map", Title: "Karte", Pins: pins})
}

func (s *Server) companyPins(r *http.Request) ([]mapPin, error) {
	list, err := s.store.Customers(r.Context())
	if err != nil {
		return nil, err
	}
	pins := make([]mapPin, 0)
	for _, acc := range list {
		title := accountTitle(acc)
		devs, err := s.store.Devices(r.Context(), acc.ID)
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		added := false
		for _, dev := range devs {
			if !dev.Place.Set {
				continue
			}
			key := placeKey(dev.Place.Latitude, dev.Place.Longitude)
			if seen[key] {
				continue
			}
			seen[key] = true
			pins = append(pins, mapPin{
				Title: title,
				Lat:   formatCoord(dev.Place.Latitude),
				Lon:   formatCoord(dev.Place.Longitude),
			})
			added = true
		}
		if !added && acc.Place.Set {
			pins = append(pins, mapPin{
				Title: title,
				Lat:   formatCoord(acc.Place.Latitude),
				Lon:   formatCoord(acc.Place.Longitude),
			})
		}
	}
	return pins, nil
}

func placeKey(lat, lon float64) string {
	return fmt.Sprintf("%.5f,%.5f", lat, lon)
}

func (s *Server) saveOwnTitle(w http.ResponseWriter, r *http.Request) {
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
			Kind: "message", Title: "Berechtigung", Error: "Titel gehören zu einem Kundenkonto",
		})
		return
	}
	s.saveTitle(w, r, acc, "/geraete")
}

func (s *Server) saveCustomerTitle(w http.ResponseWriter, r *http.Request) {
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
	s.saveTitle(w, r, owner, "/kunden/"+owner.ID+"/geraete")
}

func (s *Server) saveOwnPlace(w http.ResponseWriter, r *http.Request) {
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
			Kind: "message", Title: "Berechtigung", Error: "Die Adresse gehört zu einem Kundenkonto",
		})
		return
	}
	s.saveAccountPlace(w, r, acc, "/geraete")
}

func (s *Server) saveCustomerPlace(w http.ResponseWriter, r *http.Request) {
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
	s.saveAccountPlace(w, r, owner, "/kunden/"+owner.ID+"/geraete")
}

func (s *Server) saveAccountPlace(w http.ResponseWriter, r *http.Request, owner store.Account, base string) {
	p, msg := parsePlaceForm(r.FormValue("address"), r.FormValue("latitude"), r.FormValue("longitude"), r.FormValue("timezone"))
	if msg != "" {
		s.showDevicePage(w, r, owner, "", msg, "", http.StatusBadRequest, nil, "konto")
		return
	}
	if err := s.store.SetAccountPlace(r.Context(), owner.ID, p); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, base+"?hinweis=adresse", http.StatusSeeOther)
}

func (s *Server) saveTitle(w http.ResponseWriter, r *http.Request, owner store.Account, base string) {
	title, msg := cleanTitle(r.FormValue("title"))
	if msg != "" {
		s.showDevices(w, r, owner, "", msg, "", http.StatusBadRequest, nil)
		return
	}
	if err := s.store.SetAccountTitle(r.Context(), owner.ID, title); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, base+"?hinweis=titel", http.StatusSeeOther)
}
