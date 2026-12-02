package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultReleasesURL  = "https://api.github.com/repos/maulanaysfi/wailsail/releases?per_page=10"
	updateCheckTimeout  = 8 * time.Second
)

// UpdateInfo describes whether a newer GitHub release is available.
type UpdateInfo struct {
	Available bool   `json:"available"`
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	URL       string `json:"url"`
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

type semver struct {
	major   int
	minor   int
	patch   int
	pre     []string
	hasPre  bool
	rawTag  string
}

// CheckUpdate queries GitHub releases for a version newer than currentVersion.
// Prereleases are included only when the running build is itself a prerelease.
func (s *Service) CheckUpdate() (UpdateInfo, error) {
	return checkUpdateFromURL(context.Background(), s.httpClient(), defaultReleasesURL, s.currentVersion)
}

func (s *Service) httpClient() *http.Client {
	if s.client != nil {
		return s.client
	}
	return &http.Client{Timeout: updateCheckTimeout}
}

func checkUpdateFromURL(ctx context.Context, client *http.Client, url, currentVersion string) (UpdateInfo, error) {
	curVer, ok := parseSemver(currentVersion)
	if !ok {
		return UpdateInfo{Current: strings.TrimSpace(currentVersion)}, nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "wailsail/"+curVer.rawTag)

	resp, err := client.Do(req)
	if err != nil {
		return UpdateInfo{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return UpdateInfo{}, fmt.Errorf("releases endpoint returned HTTP %d", resp.StatusCode)
	}

	var releases []githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return UpdateInfo{}, err
	}

	var bestRel *githubRelease
	var bestVer semver
	for i := range releases {
		rel := &releases[i]
		if rel.Draft {
			continue
		}
		if (rel.Prerelease || strings.Contains(strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v"), "-")) && !curVer.hasPre {
			continue
		}
		if !strings.HasPrefix(rel.HTMLURL, "https://") {
			continue
		}
		cand, ok := parseSemver(rel.TagName)
		if !ok || compareSemver(cand, curVer) <= 0 {
			continue
		}
		if bestRel == nil || compareSemver(cand, bestVer) > 0 {
			bestRel = rel
			bestVer = cand
		}
	}

	if bestRel == nil {
		return UpdateInfo{Available: false, Current: formatDisplayTag(curVer)}, nil
	}
	return UpdateInfo{
		Available: true,
		Current:   formatDisplayTag(curVer),
		Latest:    bestRel.TagName,
		URL:       bestRel.HTMLURL,
	}, nil
}

func formatDisplayTag(v semver) string {
	return "v" + v.rawTag
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return semver{}, false
	}
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	core := s
	var pre []string
	hasPre := false
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		core = s[:dash]
		preStr := s[dash+1:]
		if preStr == "" {
			return semver{}, false
		}
		hasPre = true
		pre = strings.Split(preStr, ".")
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	nums := make([]int, 3)
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{
		major:  nums[0],
		minor:  nums[1],
		patch:  nums[2],
		pre:    pre,
		hasPre: hasPre,
		rawTag: s,
	}, true
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		return cmpInt(a.major, b.major)
	}
	if a.minor != b.minor {
		return cmpInt(a.minor, b.minor)
	}
	if a.patch != b.patch {
		return cmpInt(a.patch, b.patch)
	}
	if !a.hasPre && !b.hasPre {
		return 0
	}
	if !a.hasPre {
		return 1
	}
	if !b.hasPre {
		return -1
	}
	n := min(len(a.pre), len(b.pre))
	for i := range n {
		if a.pre[i] == b.pre[i] {
			continue
		}
		ai, aErr := strconv.Atoi(a.pre[i])
		bi, bErr := strconv.Atoi(b.pre[i])
		switch {
		case aErr == nil && bErr == nil:
			return cmpInt(ai, bi)
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		case a.pre[i] < b.pre[i]:
			return -1
		default:
			return 1
		}
	}
	return cmpInt(len(a.pre), len(b.pre))
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
