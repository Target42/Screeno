package api

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	"screeno/server/internal/display"
	"screeno/server/internal/media"
	"screeno/server/internal/store"
)

const (
	lageLandscape = "landscape"
	lageTop       = "landscape-top"
	lageLeft      = "portrait-left"
	lageRight     = "portrait-right"
)

func parseLage(raw string) (orientation, edge, msg string) {
	switch strings.TrimSpace(raw) {
	case lageLandscape:
		return display.Landscape, "", ""
	case lageTop:
		return display.Landscape, display.EdgeTop, ""
	case lageLeft:
		return display.Portrait, display.EdgeLeft, ""
	case lageRight:
		return display.Portrait, display.EdgeRight, ""
	default:
		return "", "", "Ausrichtung ist ungültig"
	}
}

func lageOf(dev store.Device) string {
	orient, edge, _, err := display.Normalize(dev.Orientation, dev.BottomEdge)
	if err != nil {
		return lageLandscape
	}
	if orient == display.Landscape {
		if edge == display.EdgeTop {
			return lageTop
		}
		return lageLandscape
	}
	if edge == display.EdgeLeft {
		return lageLeft
	}
	return lageRight
}

func (s *Server) fillMediaBars(ctx context.Context, accountID string, items []store.Media, cards []mediaCard) error {
	if len(items) == 0 || len(items) != len(cards) {
		return nil
	}
	devs, err := s.store.Devices(ctx, accountID)
	if err != nil {
		return err
	}
	ready := make([]store.Device, 0, len(devs))
	for _, dev := range devs {
		if dev.ScreenWidth > 0 && dev.ScreenHeight > 0 {
			ready = append(ready, dev)
		}
	}
	for i, item := range items {
		if len(ready) == 0 {
			cards[i].BarNote = "Sobald der Pi die Bildgröße meldet, steht hier der freie Rand."
			continue
		}
		cards[i].Bars = make([]string, 0, len(ready))
		for _, dev := range ready {
			orient, _, rot, err := display.Normalize(dev.Orientation, dev.BottomEdge)
			if err != nil {
				orient, rot = display.Landscape, 0
			}
			dev.Orientation = orient
			vw, vh := display.ViewerSize(dev.ScreenWidth, dev.ScreenHeight, rot)
			text := s.spotBarText(ctx, dev, item, vw, vh)
			if len(ready) > 1 {
				text = deviceTitle(dev) + ": " + text
			}
			cards[i].Bars = append(cards[i].Bars, text)
		}
	}
	return nil
}

func deviceTitle(dev store.Device) string {
	if strings.TrimSpace(dev.Name) != "" {
		return dev.Name
	}
	return "Ohne Namen"
}

func (s *Server) spotBarText(ctx context.Context, dev store.Device, item store.Media, canvasW, canvasH int) string {
	variant, fit := display.Rendition(dev.Orientation, item.PortraitPath != "")
	rel := item.LandscapePath
	if variant == display.Portrait {
		rel = item.PortraitPath
	}
	fileW, fileH, ok := s.renditionSize(ctx, rel, item.Format)
	if !ok {
		return "Die Fassung lässt sich gerade nicht lesen."
	}
	content := display.ContentOnScreen(fileW, fileH, item.SourceWidth, item.SourceHeight, canvasW, canvasH, fit == display.FitContain)
	bars := display.FreeBars(content, canvasW, canvasH)
	return barLabel(bars)
}

func (s *Server) renditionSize(ctx context.Context, rel, format string) (int, int, bool) {
	if rel == "" {
		return 0, 0, false
	}
	full, err := s.absData(rel)
	if err != nil {
		return 0, 0, false
	}
	var w, h int
	if format == "mp4" || strings.EqualFold(filepath.Ext(full), ".mp4") {
		w, h, err = media.FileSize(ctx, full)
	} else {
		w, h, err = media.ImageSize(full)
	}
	if err != nil || w < 1 || h < 1 {
		return 0, 0, false
	}
	return w, h, true
}

func barLabel(bars display.Bars) string {
	side, cap := bars.Side(), bars.Cap()
	switch {
	case side < 1 && cap < 1:
		return "kein freier Rand"
	case side >= cap:
		return stripLabel("links und rechts", side, bars.Usable() && bars.Left >= display.MinBar && bars.Right >= display.MinBar)
	default:
		return stripLabel("oben und unten", cap, bars.Usable() && bars.Top >= display.MinBar && bars.Bottom >= display.MinBar)
	}
}

func stripLabel(where string, px int, usable bool) string {
	text := where + " je " + strconv.Itoa(px) + " Pixel"
	if usable {
		return text + ", Einblendung möglich"
	}
	if px > 0 {
		return text + ", zu schmal für Text"
	}
	return text
}
