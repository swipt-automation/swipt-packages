package main

import (
	"cmp"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type swipStoreSource struct {
	Name string         `json:"name"`
	Icon string         `json:"icon"`
	Apps []swipStoreApp `json:"apps"`
}

type swipStoreApp struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Icon        string           `json:"icon"`
	Tracks      []swipStoreTrack `json:"tracks"`
}

type swipStoreTrack struct {
	Name     string             `json:"name"`
	Releases []swipStoreRelease `json:"releases"`
}

type swipStoreRelease struct {
	Version   string `json:"version"`
	Build     string `json:"build"`
	Date      string `json:"date"`
	Notes     string `json:"notes"`
	MinimumOS string `json:"minimumOS"`
	URL       string `json:"url"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
}

func (s releaseSource) track() string {
	if !s.Prerelease {
		return "Stable"
	}
	name := strings.ReplaceAll(s.Tag, "-", " ")
	return strings.ToUpper(name[:1]) + name[1:]
}

func writeSwipStoreSource(sources []releaseSource) {
	sources = slices.DeleteFunc(slices.Clone(sources), func(source releaseSource) bool { return source.AltStore == nil })
	slices.SortFunc(sources, func(a, b releaseSource) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.AltStore.Name), strings.ToLower(b.AltStore.Name)),
			cmp.Compare(trackOrder(a), trackOrder(b)),
			cmp.Compare(a.track(), b.track()),
			cmp.Compare(b.AltStore.Versions[0].Date, a.AltStore.Versions[0].Date),
		)
	})
	var apps []swipStoreApp
	for _, source := range sources {
		app := source.AltStore
		version := app.Versions[0]
		if len(apps) == 0 || apps[len(apps)-1].ID != app.BundleIdentifier {
			apps = append(apps, swipStoreApp{
				ID:          app.BundleIdentifier,
				Name:        app.Name,
				Description: app.LocalizedDescription,
				Icon:        app.IconURL,
			})
		}
		tracks := &apps[len(apps)-1].Tracks
		if track := source.track(); len(*tracks) == 0 || (*tracks)[len(*tracks)-1].Name != track {
			*tracks = append(*tracks, swipStoreTrack{Name: track})
		}
		releases := &(*tracks)[len(*tracks)-1].Releases
		*releases = append(*releases, swipStoreRelease{
			Version:   version.Version,
			Build:     version.BuildVersion,
			Date:      version.Date,
			Notes:     version.LocalizedDescription,
			MinimumOS: version.MinOSVersion,
			URL:       version.DownloadURL,
			Size:      version.Size,
			SHA256:    version.SHA256,
		})
	}
	content, err := json.MarshalIndent(swipStoreSource{Name: "Swipt", Icon: baseURL + "icons/swipt.png", Apps: apps}, "", "  ")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outputRoot, "swipstore.json"), append(content, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
}

func trackOrder(source releaseSource) int {
	switch {
	case !source.Prerelease:
		return 0
	case source.Tag == nightlyTag:
		return 1
	default:
		return 2
	}
}
