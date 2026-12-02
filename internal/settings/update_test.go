package settings

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.3.2-beta", "0.3.2-beta", 0},
		{"v0.3.3-beta", "0.3.2-beta", 1},
		{"0.3.2", "0.3.2-beta", 1},
		{"0.3.2-beta.2", "0.3.2-beta.1", 1},
		{"0.3.2-rc.1", "0.3.2-beta", 1},
		{"0.3.1-beta", "0.3.2-beta", -1},
		{"1.0.0", "0.9.9", 1},
	}
	for _, tc := range cases {
		va, okA := parseSemver(tc.a)
		vb, okB := parseSemver(tc.b)
		if !okA || !okB {
			t.Fatalf("failed parsing %q vs %q", tc.a, tc.b)
		}
		if got := compareSemver(va, vb); got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckUpdateFromURL(t *testing.T) {
	payload := `[
		{"tag_name":"v0.3.4-beta","html_url":"https://github.com/maulanaysfi/wailsail/releases/tag/v0.3.4-beta","draft":true,"prerelease":true},
		{"tag_name":"v0.3.3-beta","html_url":"https://github.com/maulanaysfi/wailsail/releases/tag/v0.3.3-beta","draft":false,"prerelease":true},
		{"tag_name":"v0.3.2-beta","html_url":"https://github.com/maulanaysfi/wailsail/releases/tag/v0.3.2-beta","draft":false,"prerelease":true},
		{"tag_name":"v0.3.1","html_url":"https://github.com/maulanaysfi/wailsail/releases/tag/v0.3.1","draft":false,"prerelease":false}
	]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	// Beta user receives newer non-draft beta release.
	got, err := checkUpdateFromURL(context.Background(), srv.Client(), srv.URL, "0.3.2-beta")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Available || got.Latest != "v0.3.3-beta" {
		t.Fatalf("unexpected beta update result: %+v", got)
	}

	// Stable user skips prereleases and stays up to date against v0.3.1.
	stable, err := checkUpdateFromURL(context.Background(), srv.Client(), srv.URL, "0.3.1")
	if err != nil {
		t.Fatal(err)
	}
	if stable.Available {
		t.Fatalf("expected stable user not to be offered prerelease, got %+v", stable)
	}
}
