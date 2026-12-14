package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/komodorio/helm-dashboard/v2/pkg/dashboard/objects"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/release"
	helmtime "helm.sh/helm/v3/pkg/time"
)

func TestRepoLatestVerArtifactHub(t *testing.T) {
	var searches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Has("chart_description") {
			t.Error("chart description sent to Artifact Hub")
		}
		switch query.Get("ts_query_web") {
		case "demo":
			searches.Add(1)
			_, _ = w.Write([]byte(`{"packages":[
				{"name":"demo","description":"Popular","stars":100,"repository":{"name":"popular","url":"https://popular.test"}},
				{"name":"demo","description":" Read & write ","stars":5,"repository":{"name":"match","url":"https://match.test"}},
				{"name":"other","description":"Other chart","stars":10,"repository":{"name":"other","url":"https://other.test"}},
				{"name":"demo","description":"","stars":1,"repository":{"name":"blank","url":"https://blank.test"}}
			]}`))
		case "empty":
			_, _ = w.Write([]byte(`{"packages":[]}`))
		case "failed":
			w.WriteHeader(http.StatusBadGateway)
		default:
			t.Errorf("unexpected search: %s", r.URL)
		}
	}))
	defer server.Close()
	t.Setenv("HD_ARTIFACT_HUB_URL", server.URL)
	t.Setenv("HD_NO_ARTIFACT_HUB_QUERY", "false")

	h := &HelmHandler{Contexted: &Contexted{Data: &objects.DataLayer{
		Cache: objects.NewCache(), StatusInfo: &objects.StatusInfo{},
	}}}
	app := &objects.Application{Repositories: &objects.Repositories{
		Settings: &cli.EnvSettings{RepositoryConfig: filepath.Join(t.TempDir(), "repositories.yaml")},
	}}
	router := gin.New()
	router.GET("/latestver", func(c *gin.Context) {
		c.Set(APP, app)
		h.RepoLatestVer(c)
	})

	for _, tc := range []struct {
		name, chart, description, wantRepo string
	}{
		{"less popular match", "demo", "  Read & write", "match"},
		{"different match from cache", "demo", "Popular", "popular"},
		{"missing description", "demo", "", "popular"},
		{"blank description", "demo", "  ", "popular"},
		{"stale description", "demo", "Old text", "popular"},
		{"description of another chart", "demo", "Other chart", "popular"},
		{"no results", "empty", "Popular", ""},
		{"failed search", "failed", "Popular", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := url.Values{"name": {tc.chart}}
			if tc.description != "" {
				params.Set("chart_description", tc.description)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/latestver?"+params.Encode(), nil))
			if tc.wantRepo == "" {
				if w.Code != http.StatusNoContent || w.Body.Len() != 0 {
					t.Fatalf("expected no content, got %d %s", w.Code, w.Body)
				}
				return
			}
			if w.Code != http.StatusOK {
				t.Fatalf("unexpected status %d: %s", w.Code, w.Body)
			}
			if count := searches.Load(); count != 1 {
				t.Errorf("expected one search for demo, got %d", count)
			}
			var got []RepoChartElement
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !got[0].IsSuggestedRepo || got[0].Repository != tc.wantRepo ||
				len(got[0].URLs) != 1 || got[0].URLs[0] != "https://"+tc.wantRepo+".test" {
				t.Fatalf("expected one suggestion for %s, got %+v", tc.wantRepo, got)
			}
		})
	}
}

func TestHReleaseToJSON(t *testing.T) {
	now := helmtime.Time{Time: time.Now()}

	t.Run("complete release", func(t *testing.T) {
		rel := &release.Release{
			Name:      "my-release",
			Namespace: "default",
			Version:   1,
			Info: &release.Info{
				LastDeployed: now,
				Status:       release.StatusDeployed,
			},
			Chart: &chart.Chart{
				Metadata: &chart.Metadata{
					Name:        "my-chart",
					Version:     "1.2.3",
					AppVersion:  "2.0.0",
					Icon:        "https://example.com/icon.png",
					Description: "A sample chart",
				},
			},
		}

		res := HReleaseToJSON(rel, "")
		if res == nil {
			t.Fatal("expected non-nil ReleaseElement")
		}
		if res.Name != "my-release" || res.Namespace != "default" || res.Revision != "1" {
			t.Errorf("unexpected basic fields: %+v", res)
		}
		if res.Status != release.StatusDeployed || res.Updated != now {
			t.Errorf("unexpected Info fields: %+v", res)
		}
		if res.Chart != "my-chart-1.2.3" || res.ChartName != "my-chart" || res.ChartVersion != "1.2.3" {
			t.Errorf("unexpected Chart fields: %+v", res)
		}
		if res.AppVersion != "2.0.0" || res.Icon != "https://example.com/icon.png" || res.Description != "A sample chart" {
			t.Errorf("unexpected metadata fields: %+v", res)
		}
	})

	t.Run("nil Info and nil Chart", func(t *testing.T) {
		rel := &release.Release{
			Name:      "partial-release",
			Namespace: "kube-system",
			Version:   2,
		}

		res := HReleaseToJSON(rel, "")
		if res == nil {
			t.Fatal("expected non-nil ReleaseElement")
		}
		if res.Name != "partial-release" || res.Revision != "2" {
			t.Errorf("unexpected basic fields: %+v", res)
		}
		if res.ChartName != "" || res.ChartVersion != "" {
			t.Errorf("expected empty chart fields, got: %+v", res)
		}
	})
}

func TestHReleaseToJSON_StorageNamespace(t *testing.T) {
	rel := &release.Release{
		Name:      "educates-contour",
		Namespace: "projectcontour",
		Version:   1,
	}

	res := HReleaseToJSON(rel, "educates")
	if res.Namespace != "projectcontour" {
		t.Errorf("expected release namespace projectcontour, got %q", res.Namespace)
	}
	if res.StorageNamespace != "educates" {
		t.Errorf("expected storage namespace educates, got %q", res.StorageNamespace)
	}
}

func TestHReleaseToHistElem(t *testing.T) {
	now := helmtime.Time{Time: time.Now()}

	t.Run("complete release with tests", func(t *testing.T) {
		rel := &release.Release{
			Name:    "my-release",
			Version: 3,
			Info: &release.Info{
				LastDeployed: now,
				Status:       release.StatusDeployed,
				Description:  "Install complete",
			},
			Chart: &chart.Chart{
				Metadata: &chart.Metadata{
					Name:        "my-chart",
					Version:     "1.0.0",
					AppVersion:  "1.0.0",
					Description: "Read & write",
				},
			},
			Hooks: []*release.Hook{
				{
					Events: []release.HookEvent{release.HookTest},
				},
			},
		}

		res := HReleaseToHistElem(rel)
		if res == nil {
			t.Fatal("expected non-nil HistoryElement")
		}
		if res.Revision != 3 || res.Description != "Install complete" || res.ChartDescription != "Read & write" || !res.HasTests {
			t.Errorf("unexpected fields: %+v", res)
		}
		if res.Chart != "my-chart-1.0.0" || res.ChartName != "my-chart" || res.ChartVer != "1.0.0" {
			t.Errorf("unexpected chart fields: %+v", res)
		}
	})

	t.Run("nil chart metadata", func(t *testing.T) {
		res := HReleaseToHistElem(&release.Release{
			Info:  &release.Info{Description: "Install complete"},
			Chart: &chart.Chart{},
		})
		if res.ChartDescription != "" || res.Description != "Install complete" {
			t.Errorf("unexpected descriptions: %+v", res)
		}
	})

	t.Run("nil Chart and nil Info", func(t *testing.T) {
		rel := &release.Release{
			Version: 1,
		}

		res := HReleaseToHistElem(rel)
		if res == nil {
			t.Fatal("expected non-nil HistoryElement")
		}
		if res.Revision != 1 || res.HasTests {
			t.Errorf("unexpected fields: %+v", res)
		}
	})
}
