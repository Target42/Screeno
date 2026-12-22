package api

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"screeno/server/internal/store"
	"screeno/server/internal/update"
)

func (s *Server) noteSoftware(r *http.Request, dev store.Device, bodyVersion, bodyBoard, bodyBuilt string) (store.Device, error) {
	rawVersion := firstText(r.Header.Get("X-Screeno-Version"), bodyVersion)
	rawBoard := firstText(r.Header.Get("X-Screeno-Board"), bodyBoard)
	rawBuilt := firstText(r.Header.Get("X-Screeno-Built"), bodyBuilt)
	nextVersion, nextBoard, nextBuilt := dev.SoftwareVersion, dev.Board, dev.SoftwareBuilt
	setVersion, setBoard, setBuilt := "", "", ""
	if rawVersion != "" {
		if version, ok := update.CanonicalVersion(rawVersion); ok && version != dev.SoftwareVersion {
			nextVersion = version
			setVersion = version
		}
	}
	if rawBoard != "" {
		if board, ok := update.CanonicalBoard(rawBoard); ok && board != dev.Board {
			nextBoard = board
			setBoard = board
		}
	}
	if rawBuilt != "" {
		if built, ok := update.CanonicalBuilt(rawBuilt); ok && built != dev.SoftwareBuilt {
			nextBuilt = built
			setBuilt = built
		}
	}
	if setVersion == "" && setBoard == "" && setBuilt == "" {
		return dev, nil
	}
	if err := s.store.SetSoftware(r.Context(), dev.ID, setVersion, setBoard, setBuilt); err != nil {
		return dev, err
	}
	dev.SoftwareVersion = nextVersion
	dev.Board = nextBoard
	dev.SoftwareBuilt = nextBuilt
	return dev, nil
}

func firstText(header, body string) string {
	if text := strings.TrimSpace(header); text != "" {
		return text
	}
	return strings.TrimSpace(body)
}

func (s *Server) pendingUpdate(dev store.Device) (string, bool) {
	if dev.Board == "" || dev.SoftwareVersion == "" {
		return "", false
	}
	offer, ok, err := update.ForDevice(s.dataDir, dev.Board, dev.SoftwareVersion, dev.ID)
	if err != nil {
		slog.Warn("update", "gerät", dev.ID, "err", err)
		return "", false
	}
	if !ok {
		return "", false
	}
	return offer.Version, offer.Immediate
}

func (s *Server) releaseUpdate(r *http.Request, accountID, deviceID string) (int, string, error) {
	devs, err := s.store.Devices(r.Context(), accountID)
	if err != nil {
		return 0, "", err
	}
	var dev store.Device
	found := false
	for _, item := range devs {
		if item.ID == deviceID {
			dev = item
			found = true
			break
		}
	}
	if !found {
		return http.StatusNotFound, "Gerät nicht gefunden", nil
	}
	offer, ok, err := update.ForDevice(s.dataDir, dev.Board, dev.SoftwareVersion, dev.ID)
	if err != nil {
		return http.StatusBadRequest, "Das Angebot lässt sich nicht lesen.", nil
	}
	if !ok {
		return http.StatusConflict, "Für dieses Gerät liegt kein Update bereit.", nil
	}
	if offer.Immediate {
		return 0, "", nil
	}
	if err := update.MarkImmediate(s.dataDir, dev.Board, dev.ID); err != nil {
		slog.Warn("update", "gerät", dev.ID, "err", err)
		return http.StatusBadRequest, "Das Update ließ sich nicht vormerken.", nil
	}
	return 0, "", nil
}

func (s *Server) attachUpdate(dev store.Device, state map[string]any) {
	if dev.Board == "" || dev.SoftwareVersion == "" {
		return
	}
	offer, ok, err := update.ForDevice(s.dataDir, dev.Board, dev.SoftwareVersion, dev.ID)
	if err != nil {
		slog.Warn("update", "gerät", dev.ID, "err", err)
		return
	}
	if !ok {
		return
	}
	state["update"] = map[string]any{
		"version":       offer.Version,
		"board":         offer.Board,
		"url":           "/v1/updates/" + offer.Version + "/" + offer.Board,
		"signature_url": "/v1/updates/" + offer.Version + "/" + offer.Board + "/signature",
		"immediate":     offer.Immediate,
	}
}

func (s *Server) updatePackage(w http.ResponseWriter, r *http.Request) {
	s.serveUpdate(w, r, false)
}

func (s *Server) updateSignature(w http.ResponseWriter, r *http.Request) {
	s.serveUpdate(w, r, true)
}

func (s *Server) serveUpdate(w http.ResponseWriter, r *http.Request, signature bool) {
	dev, ok := s.authenticateDevice(w, r)
	if !ok {
		return
	}
	version, vok := update.CanonicalVersion(r.PathValue("version"))
	board, bok := update.CanonicalBoard(r.PathValue("board"))
	if !vok || !bok {
		writeErr(w, http.StatusNotFound, "Update nicht gefunden")
		return
	}
	offer, found, err := update.ForDevice(s.dataDir, dev.Board, dev.SoftwareVersion, dev.ID)
	if err != nil {
		slog.Warn("update", "gerät", dev.ID, "err", err)
		writeErr(w, http.StatusNotFound, "Update nicht gefunden")
		return
	}
	if !found || offer.Version != version || offer.Board != board {
		writeErr(w, http.StatusNotFound, "Update nicht gefunden")
		return
	}
	path := offer.Package
	if signature {
		path = offer.Signature
	}
	f, err := os.Open(path)
	if err != nil {
		slog.Warn("update", "gerät", dev.ID, "err", err)
		writeErr(w, http.StatusNotFound, "Update nicht gefunden")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		slog.Warn("update", "gerät", dev.ID, "err", err)
		writeErr(w, http.StatusNotFound, "Update nicht gefunden")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "private")
	http.ServeContent(w, r, filepath.Base(path), info.ModTime(), f)
}
