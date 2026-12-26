package main

import (
	"cmp"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type storeSource struct {
	Name       string     `json:"name"`
	Identifier string     `json:"identifier"`
	SourceURL  string     `json:"sourceURL"`
	IconURL    string     `json:"iconURL"`
	Website    string     `json:"website"`
	Apps       []storeApp `json:"apps"`
	News       []any      `json:"news"`
}

type storeApp struct {
	Name                 string           `json:"name"`
	BundleIdentifier     string           `json:"bundleIdentifier"`
	DeveloperName        string           `json:"developerName"`
	LocalizedDescription string           `json:"localizedDescription"`
	IconURL              string           `json:"iconURL,omitempty"`
	Category             string           `json:"category,omitempty"`
	Versions             []storeVersion   `json:"versions"`
	AppPermissions       storePermissions `json:"appPermissions"`
}

type storeVersion struct {
	Version              string `json:"version"`
	AbsoluteVersion      string `json:"absoluteVersion"`
	BuildVersion         string `json:"buildVersion"`
	Date                 string `json:"date"`
	DownloadURL          string `json:"downloadURL"`
	Size                 int64  `json:"size"`
	SHA256               string `json:"sha256"`
	MinOSVersion         string `json:"minOSVersion"`
	LocalizedDescription string `json:"localizedDescription,omitempty"`
}

type storePermissions struct {
	Entitlements []string          `json:"entitlements"`
	Privacy      map[string]string `json:"privacy"`
}

var stores = []struct {
	name     string
	fileName string
	app      func(source releaseSource) *storeApp
}{
	{"AltStore", "altstore.json", func(source releaseSource) *storeApp { return source.AltStore }},
	{"TrollApps", "trollapps.json", func(source releaseSource) *storeApp { return source.TrollApps }},
}

func useLatestDescriptions(sources []releaseSource) {
	for _, store := range stores {
		latest := make(map[string]storeApp)
		for _, source := range sources {
			app := store.app(source)
			if app == nil {
				continue
			}
			current, exists := latest[app.BundleIdentifier]
			if !exists || app.Versions[0].Date > current.Versions[0].Date {
				latest[app.BundleIdentifier] = *app
			}
		}
		for _, source := range sources {
			if app := store.app(source); app != nil {
				app.LocalizedDescription = latest[app.BundleIdentifier].LocalizedDescription
			}
		}
	}
}

var listMarker = regexp.MustCompile(`(?m)^[*-] `)

func writeStoreSources(spec channelSpec) {
	for _, store := range stores {
		newest := make(map[string]storeApp)
		for _, source := range spec.sources {
			app := store.app(source)
			if app == nil {
				continue
			}
			current, exists := newest[source.Repository]
			if !exists || app.Versions[0].Date > current.Versions[0].Date {
				app.Versions[0].LocalizedDescription = listMarker.ReplaceAllString(strings.ReplaceAll(source.Notes, "\r\n", "\n"), "• ")
				newest[source.Repository] = *app
			}
		}
		apps := make([]storeApp, 0, len(newest))
		for _, app := range newest {
			apps = append(apps, app)
		}
		slices.SortFunc(apps, func(a, b storeApp) int {
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		content, err := json.MarshalIndent(storeSource{
			Name:       spec.label,
			Identifier: "io.swipt." + strings.TrimSuffix(store.fileName, "json") + spec.suite,
			SourceURL:  spec.url + store.fileName,
			IconURL:    baseURL + "icons/swipt.png",
			Website:    "https://swipt.io",
			Apps:       apps,
			News:       []any{},
		}, "", "  ")
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(spec.dir, store.fileName), append(content, '\n'), 0o644); err != nil {
			log.Fatal(err)
		}
	}
}
