package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"screeno/server/internal/display"
	"screeno/server/internal/domain"
	"screeno/server/internal/media"
	"screeno/server/internal/store"
	"screeno/server/internal/totp"
)

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, domain.MaxVideoBytes+1<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "Datei fehlt oder ist zu groß")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Datei fehlt")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, domain.MaxVideoBytes+1))
	if err != nil {
		internal(w, err)
		return
	}
	rec, err := s.saveUpload(r.Context(), acc.ID, header.Filename, data)
	if err != nil {
		if isMediaErr(err) {
			writeErr(w, mediaStatus(err), mediaMessage(err))
			return
		}
		internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, mediaJSON(rec))
}

// saveUpload wandelt die Datei und legt die Fassungen beim Account ab.
func (s *Server) saveUpload(ctx context.Context, accountID, filename string, data []byte) (store.Media, error) {
	landW, landH, portW, portH, err := s.framesFor(ctx, accountID)
	if err != nil {
		return store.Media{}, err
	}
	var res media.Result
	if media.IsMP4(data) {
		res, err = media.ConvertVideo(ctx, data, landW, landH, portW, portH)
	} else {
		res, err = media.ConvertTo(data, landW, landH, portW, portH)
	}
	if err != nil {
		return store.Media{}, err
	}
	id := newMediaID()
	ext := res.Ext()
	landscapeRel := path.Join("media", accountID, id+"-landscape."+ext)
	landscapeAbs, err := s.absData(landscapeRel)
	if err != nil {
		return store.Media{}, err
	}
	if err := writeFile(landscapeAbs, res.Landscape); err != nil {
		return store.Media{}, err
	}
	var portraitRel string
	if res.Portrait != nil {
		portraitRel = path.Join("media", accountID, id+"-portrait."+ext)
		portraitAbs, err := s.absData(portraitRel)
		if err != nil {
			_ = os.Remove(landscapeAbs)
			return store.Media{}, err
		}
		if err := writeFile(portraitAbs, res.Portrait); err != nil {
			_ = os.Remove(landscapeAbs)
			return store.Media{}, err
		}
	}
	rec := store.Media{
		ID:            id,
		AccountID:     accountID,
		OriginalName:  cleanName(filename),
		Format:        res.Format,
		LandscapePath: landscapeRel,
		PortraitPath:  portraitRel,
		SourceWidth:   res.SourceWidth,
		SourceHeight:  res.SourceHeight,
		DurationMs:    res.DurationMs,
		CreatedAt:     s.now().UTC(),
	}
	if err := s.store.InsertMedia(ctx, rec); err != nil {
		_ = os.Remove(landscapeAbs)
		if portraitRel != "" {
			if p, err := s.absData(portraitRel); err == nil {
				_ = os.Remove(p)
			}
		}
		return store.Media{}, err
	}
	return rec, nil
}

// framesFor nennt die Fassung des Accounts. Ohne gemeldete Bildschirme bleibt die Standardgröße.
func (s *Server) framesFor(ctx context.Context, accountID string) (int, int, int, int, error) {
	devs, err := s.store.Devices(ctx, accountID)
	if err != nil {
		return 0, 0, 0, 0, err
	}
	panels := make([]display.Panel, 0, len(devs))
	for _, dev := range devs {
		panels = append(panels, display.Panel{
			Width:       dev.ScreenWidth,
			Height:      dev.ScreenHeight,
			Orientation: dev.Orientation,
			BottomEdge:  dev.BottomEdge,
		})
	}
	landW, landH, portW, portH := display.Frames(panels)
	return landW, landH, portW, portH, nil
}

func (s *Server) listMedia(w http.ResponseWriter, r *http.Request) {
	acc, ok := s.requireAccount(w, r)
	if !ok {
		return
	}
	list, err := s.store.MediaByAccount(r.Context(), acc.ID)
	if err != nil {
		internal(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		out = append(out, mediaJSON(m))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) mediaFile(variant string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !validID(id) {
			writeErr(w, http.StatusNotFound, "Medium nicht gefunden")
			return
		}
		acc, accErr := s.currentAccount(r)
		dev, devErr := s.deviceFromHeader(r)
		if accErr != nil && devErr != nil {
			writeErr(w, http.StatusUnauthorized, "Anmeldung fehlt")
			return
		}
		m, err := s.store.Media(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "Medium nicht gefunden")
			return
		}
		if err != nil {
			internal(w, err)
			return
		}
		allowed := (accErr == nil && acc.ID == m.AccountID) ||
			(devErr == nil && dev.AccountID != "" && dev.AccountID == m.AccountID)
		if !allowed {
			writeErr(w, http.StatusNotFound, "Medium nicht gefunden")
			return
		}
		s.writeMediaFile(w, r, m, variant)
	}
}

// previewMedia zeigt die Querfassung in der Browser-Oberfläche.
// Der Kunde sieht seine Bilder, der Administrator die Bilder eines Kunden.
func (s *Server) previewMedia(w http.ResponseWriter, r *http.Request) {
	acc, err := s.currentAccount(r)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "Anmeldung fehlt")
		return
	}
	id := r.PathValue("id")
	if !validID(id) {
		writeErr(w, http.StatusNotFound, "Medium nicht gefunden")
		return
	}
	m, err := s.store.Media(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Medium nicht gefunden")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	if !s.canSeeMedia(r, acc, m) {
		writeErr(w, http.StatusNotFound, "Medium nicht gefunden")
		return
	}
	s.writeMediaFile(w, r, m, "landscape")
}

func (s *Server) canSeeMedia(r *http.Request, acc store.Account, m store.Media) bool {
	if acc.Role == store.RoleCustomer {
		return acc.ID == m.AccountID
	}
	if acc.Role != store.RoleAdmin {
		return false
	}
	owner, err := s.store.Account(r.Context(), m.AccountID)
	return err == nil && owner.Role == store.RoleCustomer
}

func (s *Server) writeMediaFile(w http.ResponseWriter, r *http.Request, m store.Media, variant string) {
	rel := m.LandscapePath
	if variant == "portrait" {
		if m.PortraitPath == "" {
			writeErr(w, http.StatusNotFound, "Keine Hochkant-Fassung")
			return
		}
		rel = m.PortraitPath
	}
	full, err := s.absData(rel)
	if err != nil {
		internal(w, err)
		return
	}
	f, err := os.Open(full)
	if err != nil {
		writeErr(w, http.StatusNotFound, "Datei fehlt")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", contentType(m.Format))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, filepath.Base(full), m.CreatedAt, f)
}

func (s *Server) deviceFromHeader(r *http.Request) (store.Device, error) {
	id, ok := canonicalUUID(r.Header.Get("X-Device-Id"))
	if !ok {
		return store.Device{}, errUnauth
	}
	secret, _, err := totp.CanonicalSecret(r.Header.Get("X-Device-Secret"))
	if err != nil {
		return store.Device{}, errUnauth
	}
	dev, err := s.store.AuthenticateDevice(r.Context(), id, secret, s.now())
	if err != nil {
		return store.Device{}, errUnauth
	}
	return dev, nil
}

func mediaJSON(m store.Media) map[string]any {
	return map[string]any{
		"id":            m.ID,
		"original_name": m.OriginalName,
		"source_width":  m.SourceWidth,
		"source_height": m.SourceHeight,
		"has_portrait":  m.PortraitPath != "",
		"landscape_url": "/v1/media/" + m.ID + "/landscape",
		"portrait_url":  portraitURL(m),
		"content_type":  contentType(m.Format),
	}
}

func portraitURL(m store.Media) any {
	if m.PortraitPath == "" {
		return nil
	}
	return "/v1/media/" + m.ID + "/portrait"
}

func contentType(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "mp4":
		return "video/mp4"
	default:
		return "image/jpeg"
	}
}

func mediaStatus(err error) int {
	switch {
	case errors.Is(err, media.ErrFormat), errors.Is(err, media.ErrConvert),
		errors.Is(err, media.ErrEdge), errors.Is(err, media.ErrTooLarge),
		errors.Is(err, media.ErrTooLong), errors.Is(err, media.ErrTool):
		return http.StatusBadRequest
	default:
		return http.StatusBadRequest
	}
}

func isMediaErr(err error) bool {
	return errors.Is(err, media.ErrFormat) || errors.Is(err, media.ErrTooLarge) ||
		errors.Is(err, media.ErrEdge) || errors.Is(err, media.ErrConvert) ||
		errors.Is(err, media.ErrTooLong) || errors.Is(err, media.ErrTool)
}

func mediaMessage(err error) string {
	switch {
	case errors.Is(err, media.ErrFormat):
		return "Nur JPEG, PNG oder MP4"
	case errors.Is(err, media.ErrTooLarge):
		return "Datei ist zu groß"
	case errors.Is(err, media.ErrTooLong):
		return "Video ist länger als 30 Sekunden"
	case errors.Is(err, media.ErrTool):
		return "Video braucht ffmpeg auf dem Server"
	case errors.Is(err, media.ErrEdge):
		return "Bildkante ist länger als 8192 Pixel"
	default:
		return "Datei lässt sich nicht wandeln"
	}
}

func cleanName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == string(filepath.Separator) || name == "" {
		return "bild"
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// removeCustomerMedia löscht den Bilderordner eines Kontos. Fehlt er, ist das kein Fehler.
func (s *Server) removeCustomerMedia(accountID string) error {
	if !validID(accountID) {
		return errors.New("konto-id")
	}
	dir, err := s.absData(path.Join("media", accountID))
	if err != nil {
		return err
	}
	err = os.RemoveAll(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Server) absData(rel string) (string, error) {
	rel = path.Clean("/" + rel)[1:]
	root, err := filepath.Abs(s.dataDir)
	if err != nil {
		return "", err
	}
	full := filepath.Clean(filepath.Join(root, filepath.FromSlash(rel)))
	check, err := filepath.Rel(root, full)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return "", errors.New("pfad außerhalb des datenverzeichnisses")
	}
	return full, nil
}

func writeFile(full string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return err
	}
	ok = true
	return nil
}

func newMediaID() string {
	token, err := newToken()
	if err != nil {
		panic(err)
	}
	return token[:32]
}
