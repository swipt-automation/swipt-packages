package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"debug/macho"
	"encoding/binary"
	"encoding/json"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"howett.net/plist"
)

type githubRelease struct {
	Tag         string        `json:"tag_name"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	Body        string        `json:"body"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Digest      string `json:"digest"`
	DownloadURL string `json:"browser_download_url"`
}

type releaseMetadata struct {
	Version  string       `json:"version"`
	Packages []debPackage `json:"packages"`
}

var storeCategories = map[string]string{
	"public.app-category.developer-tools": "developer",
	"public.app-category.utilities":       "utilities",
}

var listMarker = regexp.MustCompile(`(?m)^[*-] `)

func syncReleases() {
	repository := os.Getenv("GITHUB_REPOSITORY")
	projectDir := filepath.Join(sourcesRoot, path.Base(repository))
	files, err := filepath.Glob(filepath.Join(projectDir, "*.json"))
	if err != nil {
		log.Fatal(err)
	}
	synced := make(map[string]releaseSource)
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			log.Fatal(err)
		}
		var source releaseSource
		parseJSON(content, &source)
		synced[source.Tag] = source
	}
	if err := os.RemoveAll(projectDir); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		log.Fatal(err)
	}

	var pages [][]githubRelease
	parseJSON(run("gh", "api", "--paginate", "--slurp", "repos/"+repository+"/releases?per_page=100"), &pages)
	releases := slices.Concat(pages...)
	slices.SortFunc(releases, func(a, b githubRelease) int {
		return cmp.Compare(b.PublishedAt, a.PublishedAt)
	})

	iconSynced := false
	for _, release := range releases {
		metadataAsset := release.asset("metadata.json")
		if release.Draft || metadataAsset == nil {
			continue
		}
		if icon := release.asset("icon.png"); icon != nil && !iconSynced {
			if err := os.WriteFile(filepath.Join(projectDir, "icon.png"), icon.download(), 0o644); err != nil {
				log.Fatal(err)
			}
			iconSynced = true
		}
		var metadata releaseMetadata
		parseJSON(metadataAsset.download(), &metadata)
		source := releaseSource{
			Repository: repository,
			Tag:        release.Tag,
			Prerelease: release.Prerelease,
			Notes:      listMarker.ReplaceAllString(strings.ReplaceAll(release.Body, "\r\n", "\n"), "• "),
			Packages:   metadata.Packages,
			AltStore:   release.describeApp(".ipa", metadata, synced[release.Tag].AltStore),
			TrollApps:  release.describeApp(".tipa", metadata, synced[release.Tag].TrollApps),
		}
		content, err := json.MarshalIndent(source, "", "  ")
		if err != nil {
			log.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projectDir, release.Tag+".json"), append(content, '\n'), 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

func (r githubRelease) asset(name string) *githubAsset {
	for _, asset := range r.Assets {
		if asset.Name == name {
			return &asset
		}
	}
	return nil
}

func (a githubAsset) download() []byte {
	return run("curl", "-fsSL", "--retry", "3", a.DownloadURL)
}

func (r githubRelease) describeApp(extension string, metadata releaseMetadata, synced *storeApp) *storeApp {
	index := slices.IndexFunc(r.Assets, func(asset githubAsset) bool {
		return path.Ext(asset.Name) == extension
	})
	if index < 0 {
		return nil
	}
	asset := r.Assets[index]
	checksum := strings.TrimPrefix(asset.Digest, "sha256:")
	if synced != nil && synced.Versions[0].SHA256 == checksum {
		return synced
	}
	content := asset.download()
	archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		log.Fatalf("%s: %v", asset.DownloadURL, err)
	}

	var info map[string]any
	entitlements := make(map[string]any)
	privacy := make(map[string]string)
	for _, pattern := range []string{"Payload/*.app/PlugIns/*.appex/Info.plist", "Payload/*.app/Info.plist"} {
		matches, err := fs.Glob(archive, pattern)
		if err != nil {
			log.Fatal(err)
		}
		for _, match := range matches {
			info = parsePlist(readArchived(archive, match))
			maps.Copy(entitlements, readEntitlements(readArchived(archive, path.Join(path.Dir(match), info["CFBundleExecutable"].(string)))))
			for key, value := range info {
				if description, isString := value.(string); isString && strings.Contains(key, "UsageDescription") {
					privacy[key] = description
				}
			}
		}
	}
	if info == nil {
		log.Fatal("missing Info.plist in ", asset.DownloadURL)
	}

	entitlementKeys := slices.AppendSeq([]string{}, maps.Keys(entitlements))
	slices.Sort(entitlementKeys)
	build := info["CFBundleVersion"].(string)
	absoluteVersion := metadata.Version
	if r.Prerelease {
		absoluteVersion += " (" + build + ")"
	}
	category, _ := info["LSApplicationCategoryType"].(string)
	return &storeApp{
		Name:                 info["CFBundleDisplayName"].(string),
		BundleIdentifier:     info["CFBundleIdentifier"].(string),
		DeveloperName:        "nekohasekai",
		LocalizedDescription: controlField(metadata.Packages[0].Control, "Description"),
		Category:             storeCategories[category],
		Versions: []storeVersion{{
			Version:         info["CFBundleShortVersionString"].(string),
			AbsoluteVersion: absoluteVersion,
			BuildVersion:    build,
			Date:            r.PublishedAt,
			DownloadURL:     asset.DownloadURL,
			Size:            asset.Size,
			SHA256:          checksum,
			MinOSVersion:    info["MinimumOSVersion"].(string),
		}},
		AppPermissions: storePermissions{
			Entitlements: entitlementKeys,
			Privacy:      privacy,
		},
	}
}

func readEntitlements(executable []byte) map[string]any {
	const (
		loadCommandCodeSignature = 0x1d
		entitlementsSlot         = 5
	)
	file, err := macho.NewFile(bytes.NewReader(executable))
	if err != nil {
		log.Fatal(err)
	}
	for _, load := range file.Loads {
		command := load.Raw()
		if file.ByteOrder.Uint32(command) != loadCommandCodeSignature {
			continue
		}
		signature := executable[file.ByteOrder.Uint32(command[8:]):]
		for index := range binary.BigEndian.Uint32(signature[8:]) {
			slot := signature[12+index*8:]
			if binary.BigEndian.Uint32(slot) == entitlementsSlot {
				blob := signature[binary.BigEndian.Uint32(slot[4:]):]
				return parsePlist(blob[8:binary.BigEndian.Uint32(blob[4:])])
			}
		}
	}
	return nil
}

func readArchived(archive *zip.Reader, name string) []byte {
	content, err := fs.ReadFile(archive, name)
	if err != nil {
		log.Fatal(err)
	}
	return content
}

func parsePlist(content []byte) map[string]any {
	var values map[string]any
	if _, err := plist.Unmarshal(content, &values); err != nil {
		log.Fatal(err)
	}
	return values
}

func parseJSON(content []byte, value any) {
	if err := json.Unmarshal(content, value); err != nil {
		log.Fatal(err)
	}
}

func run(name string, args ...string) []byte {
	command := exec.Command(name, args...)
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		log.Fatalf("%s: %v", name, err)
	}
	return output
}
