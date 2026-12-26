package main

import (
	"bytes"
	"cmp"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	baseURL     = "https://packages.swipt.io/"
	outputRoot  = "build/site"
	sourcesRoot = "sources"
	assetsRoot  = "assets"
	nightlyTag  = "nightly"
)

type releaseSource struct {
	Repository string       `json:"repository"`
	Tag        string       `json:"tag"`
	Prerelease bool         `json:"prerelease"`
	Notes      string       `json:"notes"`
	Packages   []debPackage `json:"packages"`
	AltStore   *storeApp    `json:"altstore,omitempty"`
	TrollApps  *storeApp    `json:"trollapps,omitempty"`
}

func (s releaseSource) isExperimental() bool {
	return s.Prerelease && s.Tag != nightlyTag
}

type debPackage struct {
	Asset   string `json:"asset"`
	Control string `json:"control"`
	Size    int64  `json:"size"`
	MD5     string `json:"md5"`
	SHA1    string `json:"sha1"`
	SHA256  string `json:"sha256"`
	SHA512  string `json:"sha512"`
}

type packageEntry struct {
	pkg         debPackage
	prerelease  bool
	downloadURL string
	iconRelPath string
	packageID   string
	arch        string
	version     string
}

type indexArtifact struct {
	name   string
	data   []byte
	md5    string
	sha1   string
	sha256 string
	sha512 string
}

type packageSummary struct {
	packageID     string
	name          string
	version       string
	description   string
	homepage      string
	iconRelPath   string
	architectures []string
}

type channelSpec struct {
	dir         string
	url         string
	relRoot     string
	origin      string
	label       string
	suite       string
	codename    string
	description string
	nightly     bool
	hasStable   bool
	cydiaIcon   []byte
	entries     []packageEntry
	sources     []releaseSource
	now         time.Time
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: swipt-packages build | sync")
	}
	switch os.Args[1] {
	case "build":
		buildSite()
	case "sync":
		syncReleases()
	default:
		log.Fatal("unknown command: ", os.Args[1])
	}
}

func buildSite() {
	if err := os.RemoveAll(outputRoot); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(outputRoot, 0o755); err != nil {
		log.Fatal(err)
	}

	cydiaIcon, err := os.ReadFile(filepath.Join(assetsRoot, "CydiaIcon.png"))
	if err != nil {
		log.Fatal(err)
	}
	faviconSVG, err := os.ReadFile(filepath.Join(assetsRoot, "icon.svg"))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outputRoot, "icon.svg"), faviconSVG, 0o644); err != nil {
		log.Fatal(err)
	}

	entries, sources := loadSources()
	writeSwipStoreSource(sources)
	sources = slices.DeleteFunc(sources, releaseSource.isExperimental)
	var stableEntries []packageEntry
	for _, entry := range entries {
		if !entry.prerelease {
			stableEntries = append(stableEntries, entry)
		}
	}

	var stableSources []releaseSource
	for _, source := range sources {
		if !source.Prerelease {
			stableSources = append(stableSources, source)
		}
	}

	now := time.Now().UTC()
	hasStable := len(stableEntries) > 0

	if hasStable {
		buildChannel(channelSpec{
			dir:         outputRoot,
			url:         baseURL,
			relRoot:     "",
			origin:      "Swipt",
			label:       "Swipt",
			suite:       "stable",
			codename:    "swipt",
			description: "Official repository for Swipt iOS packages.",
			nightly:     false,
			hasStable:   true,
			cydiaIcon:   cydiaIcon,
			entries:     stableEntries,
			sources:     stableSources,
			now:         now,
		})
	} else {
		if err := os.WriteFile(filepath.Join(outputRoot, "CydiaIcon.png"), cydiaIcon, 0o644); err != nil {
			log.Fatal(err)
		}
		rootLanding := renderLandingPage(channelSpec{
			url:         baseURL + "nightly/",
			relRoot:     "",
			description: "Official repository for Swipt iOS packages (nightly builds).",
			nightly:     true,
			hasStable:   false,
		}, summarizePackages(entries))
		if err := os.WriteFile(filepath.Join(outputRoot, "index.html"), []byte(rootLanding), 0o644); err != nil {
			log.Fatal(err)
		}
	}

	if len(entries) > 0 {
		buildChannel(channelSpec{
			dir:         filepath.Join(outputRoot, "nightly"),
			url:         baseURL + "nightly/",
			relRoot:     "../",
			origin:      "Swipt Nightly",
			label:       "Swipt Nightly",
			suite:       "nightly",
			codename:    "swipt-nightly",
			description: "Official repository for Swipt iOS packages (including nightly builds).",
			nightly:     true,
			hasStable:   hasStable,
			cydiaIcon:   cydiaIcon,
			entries:     entries,
			sources:     sources,
			now:         now,
		})
	}
}

func loadSources() ([]packageEntry, []releaseSource) {
	projects, err := os.ReadDir(sourcesRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		log.Fatal(err)
	}

	var entries []packageEntry
	var sources []releaseSource
	for _, projectEntry := range projects {
		if !projectEntry.IsDir() {
			continue
		}
		project := projectEntry.Name()
		projectDir := filepath.Join(sourcesRoot, project)

		iconRelPath := ""
		if iconBytes, err := os.ReadFile(filepath.Join(projectDir, "icon.png")); err == nil {
			iconsDir := filepath.Join(outputRoot, "icons")
			if err := os.MkdirAll(iconsDir, 0o755); err != nil {
				log.Fatal(err)
			}
			iconRelPath = "icons/" + project + ".png"
			if err := os.WriteFile(filepath.Join(outputRoot, iconRelPath), iconBytes, 0o644); err != nil {
				log.Fatal(err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			log.Fatal(err)
		}

		files, err := os.ReadDir(projectDir)
		if err != nil {
			log.Fatal(err)
		}
		for _, file := range files {
			if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(projectDir, file.Name()))
			if err != nil {
				log.Fatal(err)
			}
			var src releaseSource
			if err := json.Unmarshal(raw, &src); err != nil {
				log.Fatalf("%s/%s: %v", project, file.Name(), err)
			}
			for _, app := range []*storeApp{src.AltStore, src.TrollApps} {
				if app != nil {
					app.IconURL = baseURL + iconRelPath
					app.Versions[0].LocalizedDescription = src.Notes
				}
			}
			sources = append(sources, src)
			if src.isExperimental() {
				continue
			}
			for _, pkg := range src.Packages {
				downloadURL := "https://github.com/" + src.Repository + "/releases/download/" + src.Tag + "/" + pkg.Asset
				control := strings.TrimSpace(pkg.Control)
				if iconRelPath != "" && controlField(control, "Icon") == "" {
					control += "\nIcon: " + baseURL + iconRelPath
				}
				pkg.Control = control
				entries = append(entries, packageEntry{
					pkg:         pkg,
					prerelease:  src.Prerelease,
					downloadURL: downloadURL,
					iconRelPath: iconRelPath,
					packageID:   controlField(control, "Package"),
					arch:        controlField(control, "Architecture"),
					version:     controlField(control, "Version"),
				})
			}
		}
	}

	slices.SortFunc(entries, func(a, b packageEntry) int {
		return cmp.Or(
			cmp.Compare(a.packageID, b.packageID),
			cmp.Compare(a.arch, b.arch),
			compareDebianVersion(a.version, b.version),
			cmp.Compare(a.downloadURL, b.downloadURL),
		)
	})
	useLatestDescriptions(sources)
	return entries, sources
}

func buildChannel(spec channelSpec) {
	if err := os.MkdirAll(spec.dir, 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(spec.dir, "CydiaIcon.png"), spec.cydiaIcon, 0o644); err != nil {
		log.Fatal(err)
	}

	var packagesBuilder strings.Builder
	var architectures []string
	for _, entry := range spec.entries {
		if entry.arch != "" && !slices.Contains(architectures, entry.arch) {
			architectures = append(architectures, entry.arch)
		}
		fmt.Fprintf(
			&packagesBuilder,
			"%s\nFilename: %s\nSize: %d\nMD5sum: %s\nSHA1: %s\nSHA256: %s\nSHA512: %s\n\n",
			strings.TrimSpace(entry.pkg.Control),
			entry.downloadURL,
			entry.pkg.Size,
			entry.pkg.MD5,
			entry.pkg.SHA1,
			entry.pkg.SHA256,
			entry.pkg.SHA512,
		)
	}
	slices.Sort(architectures)
	packagesRaw := []byte(packagesBuilder.String())
	xzBytes := compressXZ(packagesRaw)

	// Cloudflare caches .gz and .bz2 for 4h by extension while leaving Release, Packages, and .xz at origin 600s TTL.
	artifacts := []indexArtifact{
		newIndexArtifact("Packages", packagesRaw),
		newIndexArtifact("Packages.xz", xzBytes),
	}
	for _, artifact := range artifacts {
		if err := os.WriteFile(filepath.Join(spec.dir, artifact.name), artifact.data, 0o644); err != nil {
			log.Fatal(err)
		}
	}

	releaseText := renderRelease(spec, architectures, artifacts)
	if err := os.WriteFile(filepath.Join(spec.dir, "Release"), []byte(releaseText), 0o644); err != nil {
		log.Fatal(err)
	}
	writeStoreSources(spec)
	landingHTML := renderLandingPage(spec, summarizePackages(spec.entries))
	if err := os.WriteFile(filepath.Join(spec.dir, "index.html"), []byte(landingHTML), 0o644); err != nil {
		log.Fatal(err)
	}
}

func newIndexArtifact(name string, data []byte) indexArtifact {
	md5Sum := md5.Sum(data)
	sha1Sum := sha1.Sum(data)
	sha256Sum := sha256.Sum256(data)
	sha512Sum := sha512.Sum512(data)
	return indexArtifact{
		name:   name,
		data:   data,
		md5:    hex.EncodeToString(md5Sum[:]),
		sha1:   hex.EncodeToString(sha1Sum[:]),
		sha256: hex.EncodeToString(sha256Sum[:]),
		sha512: hex.EncodeToString(sha512Sum[:]),
	}
}

func compressXZ(input []byte) []byte {
	cmd := exec.Command("xz", "-9e", "-c")
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("xz: %v: %s", err, stderr.String())
	}
	return stdout.Bytes()
}

func renderRelease(spec channelSpec, architectures []string, artifacts []indexArtifact) string {
	// Sileo rejects repositories whose Release omits Architectures or Components (Sileo RepoManager.swift:629-656).
	var builder strings.Builder
	fmt.Fprintf(
		&builder,
		"Origin: %s\nLabel: %s\nSuite: %s\nVersion: 1.0\nCodename: %s\nArchitectures: %s\nComponents: main\nDescription: %s\nDate: %s\n",
		spec.origin,
		spec.label,
		spec.suite,
		spec.codename,
		strings.Join(architectures, " "),
		spec.description,
		spec.now.Format("Mon, 02 Jan 2006 15:04:05 +0000"),
	)
	for _, table := range []struct {
		header string
		digest func(indexArtifact) string
	}{
		{header: "MD5Sum", digest: func(a indexArtifact) string { return a.md5 }},
		{header: "SHA1", digest: func(a indexArtifact) string { return a.sha1 }},
		{header: "SHA256", digest: func(a indexArtifact) string { return a.sha256 }},
		{header: "SHA512", digest: func(a indexArtifact) string { return a.sha512 }},
	} {
		fmt.Fprintf(&builder, "%s:\n", table.header)
		for _, artifact := range artifacts {
			fmt.Fprintf(&builder, " %s %d %s\n", table.digest(artifact), len(artifact.data), artifact.name)
		}
	}
	return builder.String()
}

func summarizePackages(entries []packageEntry) []packageSummary {
	byID := make(map[string]*packageSummary)
	for _, entry := range entries {
		summary, exists := byID[entry.packageID]
		if !exists {
			name := controlField(entry.pkg.Control, "Name")
			if name == "" {
				name = entry.packageID
			}
			summary = &packageSummary{
				packageID:   entry.packageID,
				name:        name,
				version:     entry.version,
				description: controlField(entry.pkg.Control, "Description"),
				homepage:    controlField(entry.pkg.Control, "Homepage"),
				iconRelPath: entry.iconRelPath,
			}
			if entry.arch != "" {
				summary.architectures = []string{entry.arch}
			}
			byID[entry.packageID] = summary
			continue
		}
		cmpVer := compareDebianVersion(entry.version, summary.version)
		if cmpVer > 0 {
			summary.version = entry.version
			if desc := controlField(entry.pkg.Control, "Description"); desc != "" {
				summary.description = desc
			}
			if home := controlField(entry.pkg.Control, "Homepage"); home != "" {
				summary.homepage = home
			}
			if entry.iconRelPath != "" {
				summary.iconRelPath = entry.iconRelPath
			}
			summary.architectures = nil
			if entry.arch != "" {
				summary.architectures = []string{entry.arch}
			}
		} else if cmpVer == 0 && entry.arch != "" && !slices.Contains(summary.architectures, entry.arch) {
			summary.architectures = append(summary.architectures, entry.arch)
		}
	}

	summaries := make([]packageSummary, 0, len(byID))
	for _, summary := range byID {
		slices.Sort(summary.architectures)
		summaries = append(summaries, *summary)
	}
	slices.SortFunc(summaries, func(a, b packageSummary) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)),
			cmp.Compare(a.packageID, b.packageID),
		)
	})
	return summaries
}

func renderLandingPage(spec channelSpec, packages []packageSummary) string {
	title := "Swipt Packages"
	if spec.nightly && spec.hasStable {
		title = "Swipt Packages · Nightly"
	}

	tabsHTML := ""
	if spec.hasStable {
		stableHref := "./"
		nightlyHref := "nightly/"
		stableClass := "tab active"
		nightlyClass := "tab"
		if spec.nightly {
			stableHref = "../"
			nightlyHref = "./"
			stableClass = "tab"
			nightlyClass = "tab active"
		}
		tabsHTML = fmt.Sprintf(
			`<nav class="tabs" aria-label="Channel"><a class="%s" href="%s">Stable</a><a class="%s" href="%s">Nightly</a></nav>`,
			stableClass,
			html.EscapeString(stableHref),
			nightlyClass,
			html.EscapeString(nightlyHref),
		)
	}

	var urlsHTML strings.Builder
	fmt.Fprintf(&urlsHTML, `<h2>APT</h2><code class="url">%s</code>`, html.EscapeString(spec.url))
	for _, store := range stores {
		fmt.Fprintf(&urlsHTML, `<h2>%s</h2><code class="url">%s</code>`, store.name, html.EscapeString(spec.url+store.fileName))
	}

	var packagesHTML strings.Builder
	packagesHTML.WriteString(`<div class="pkg-list">`)
	for _, pkg := range packages {
		iconTag := ""
		if pkg.iconRelPath != "" {
			iconTag = fmt.Sprintf(`<img class="pkg-icon" src="%s" alt="">`, html.EscapeString(spec.relRoot+pkg.iconRelPath))
		}
		nameHTML := html.EscapeString(pkg.name)
		if pkg.homepage != "" {
			nameHTML = fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(pkg.homepage), nameHTML)
		}
		meta := pkg.version
		if len(pkg.architectures) > 0 {
			meta += " · " + strings.Join(pkg.architectures, ", ")
		}
		descHTML := ""
		if pkg.description != "" {
			descHTML = fmt.Sprintf(`<p class="pkg-desc">%s</p>`, html.EscapeString(pkg.description))
		}
		fmt.Fprintf(
			&packagesHTML,
			`<article class="pkg">%s<div class="pkg-body"><div class="pkg-head"><span class="pkg-name">%s</span><span class="pkg-ver">%s</span></div><div class="pkg-id">%s</div>%s</div></article>`,
			iconTag,
			nameHTML,
			html.EscapeString(meta),
			html.EscapeString(pkg.packageID),
			descHTML,
		)
	}
	packagesHTML.WriteString(`</div>`)

	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<link rel="icon" href="%sicon.svg" type="image/svg+xml">
<style>
:root { color-scheme: light dark; --bg: #f5f5f7; --card: #fff; --ink: #1d1d1f; --muted: #6e6e73; --border: rgba(0,0,0,.08); --accent: #0071e3; --surface: rgba(0,0,0,.04); }
@media (prefers-color-scheme: dark) { :root { --bg: #0b0c10; --card: #16181d; --ink: #f5f5f7; --muted: #98989d; --border: rgba(255,255,255,.1); --accent: #0a84ff; --surface: rgba(255,255,255,.07); } }
* { box-sizing: border-box; }
body { margin: 0; min-height: 100vh; padding: 40px 20px; background: var(--bg); color: var(--ink); display: flex; align-items: center; justify-content: center; font: 15px/1.5 -apple-system, BlinkMacSystemFont, system-ui, sans-serif; }
.container { width: min(560px, 100%%); background: var(--card); border: 1px solid var(--border); border-radius: 24px; padding: 32px 28px; }
.header { text-align: center; margin-bottom: 22px; }
.repo-icon { width: 68px; height: 68px; border-radius: 16px; display: block; margin: 0 auto 14px; }
h1 { margin: 0; font-size: 24px; letter-spacing: -.01em; }
.subtitle { margin: 6px 0 0; color: var(--muted); font-size: 14px; }
.tabs { display: grid; grid-template-columns: 1fr 1fr; gap: 6px; padding: 4px; border-radius: 12px; background: var(--surface); margin-bottom: 14px; }
.tab { text-align: center; text-decoration: none; padding: 7px 12px; border-radius: 9px; font-size: 13px; font-weight: 600; color: var(--muted); }
.tab.active { background: var(--card); color: var(--ink); box-shadow: 0 1px 3px rgba(0,0,0,.08); }
code.url { display: block; margin-bottom: 14px; padding: 11px 14px; border-radius: 12px; background: var(--surface); font: 13px/1.4 ui-monospace, SFMono-Regular, Menlo, monospace; user-select: all; overflow-x: auto; }
.panel { border-top: 1px solid var(--border); padding-top: 18px; margin-top: 20px; }
h2 { margin: 0 0 12px; font-size: 12px; text-transform: uppercase; letter-spacing: .05em; color: var(--muted); }
.pkg-list { display: flex; flex-direction: column; gap: 12px; }
.pkg { display: flex; gap: 14px; align-items: flex-start; padding: 12px; border-radius: 14px; background: var(--surface); }
.pkg-icon { width: 48px; height: 48px; border-radius: 11px; flex: 0 0 auto; }
.pkg-body { min-width: 0; flex: 1; }
.pkg-head { display: flex; flex-wrap: wrap; align-items: baseline; justify-content: space-between; gap: 6px 12px; }
.pkg-name { font-weight: 600; font-size: 15px; }
.pkg-name a { color: inherit; text-decoration: none; }
.pkg-name a:hover { color: var(--accent); }
.pkg-ver { font: 12px/1.4 ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--muted); }
.pkg-id { font: 12px/1.4 ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--muted); margin-top: 1px; }
.pkg-desc { margin: 6px 0 0; font-size: 13px; color: var(--muted); }
.footer { margin-top: 22px; padding-top: 16px; border-top: 1px solid var(--border); text-align: center; font-size: 13px; color: var(--muted); }
.footer a { color: var(--accent); text-decoration: none; }
</style>
</head>
<body>
  <main class="container">
    <div class="header">
      <img class="repo-icon" src="CydiaIcon.png" alt="Swipt">
      <h1>Swipt Packages</h1>
      <p class="subtitle">%s</p>
    </div>
    %s
    %s
    <section class="panel">
      <h2>Packages</h2>
      %s
    </section>
    <footer class="footer">
      <a href="https://swipt.io">Swipt</a> · <a href="https://github.com/swipt-automation/swipt-packages">GitHub</a>
    </footer>
  </main>
</body>
</html>
`,
		html.EscapeString(title),
		html.EscapeString(spec.relRoot),
		html.EscapeString(spec.description),
		tabsHTML,
		urlsHTML.String(),
		packagesHTML.String(),
	)
}

func controlField(control, key string) string {
	prefix := key + ":"
	for _, line := range strings.Split(control, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(line[len(prefix):])
		}
	}
	return ""
}

func compareDebianVersion(a, b string) int {
	aEpoch, aUpstream, aRevision := splitDebianVersion(a)
	bEpoch, bUpstream, bRevision := splitDebianVersion(b)
	return cmp.Or(
		compareDigits(aEpoch, bEpoch),
		compareDebianPart(aUpstream, bUpstream),
		compareDebianPart(aRevision, bRevision),
	)
}

func splitDebianVersion(version string) (epoch, upstream, revision string) {
	epoch = "0"
	rest := version
	if colon := strings.IndexByte(rest, ':'); colon >= 0 {
		epoch = rest[:colon]
		rest = rest[colon+1:]
	}
	if dash := strings.LastIndexByte(rest, '-'); dash >= 0 {
		return epoch, rest[:dash], rest[dash+1:]
	}
	return epoch, rest, "0"
}

func compareDebianPart(a, b string) int {
	for len(a) > 0 || len(b) > 0 {
		for (len(a) > 0 && !isASCIIDigit(a[0])) || (len(b) > 0 && !isASCIIDigit(b[0])) {
			ac := debianCharOrder(firstByte(a))
			bc := debianCharOrder(firstByte(b))
			if ac != bc {
				return cmp.Compare(ac, bc)
			}
			if len(a) > 0 {
				a = a[1:]
			}
			if len(b) > 0 {
				b = b[1:]
			}
		}
		var aNum, bNum string
		aNum, a = cutLeadingDigits(a)
		bNum, b = cutLeadingDigits(b)
		if diff := compareDigits(aNum, bNum); diff != 0 {
			return diff
		}
	}
	return 0
}

func compareDigits(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}

func cutLeadingDigits(s string) (digits, rest string) {
	i := 0
	for i < len(s) && isASCIIDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

func firstByte(s string) byte {
	if len(s) == 0 {
		return 0
	}
	return s[0]
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func debianCharOrder(c byte) int {
	switch {
	case c == '~':
		return -1
	case c == 0 || isASCIIDigit(c):
		return 0
	case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z'):
		return int(c)
	default:
		return int(c) + 256
	}
}
