package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/komodorio/helm-dashboard/v2/pkg/dashboard/objects"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/cli"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	helmtime "helm.sh/helm/v3/pkg/time"
	"k8s.io/cli-runtime/pkg/genericclioptions"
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

func TestRepoLatestVerAcrossRepositories(t *testing.T) {
	dir := t.TempDir()
	settings := cli.New()
	settings.RepositoryConfig = filepath.Join(dir, "repositories.yaml")
	settings.RepositoryCache = dir

	files := map[string]string{
		"repositories.yaml": `apiVersion: ""
repositories:
- name: mirror
  url: https://mirror.test
- name: upstream
  url: https://upstream.test
- name: copy
  url: https://copy.test
`,
		"mirror-index.yaml": `apiVersion: v1
entries:
  demo:
  - {apiVersion: v2, name: demo, version: 1.9.0, urls: [demo.tgz]}
  tagged:
  - {apiVersion: v2, name: tagged, version: v1.9.0, urls: [tagged.tgz]}
`,
		"upstream-index.yaml": `apiVersion: v1
entries:
  demo:
  - {apiVersion: v2, name: demo, version: 1.10.0, urls: [demo.tgz]}
  tagged:
  - {apiVersion: v2, name: tagged, version: 1.10.0, urls: [tagged.tgz]}
`,
		"copy-index.yaml": `apiVersion: v1
entries:
  demo:
  - {apiVersion: v2, name: demo, version: 1.10.0, urls: [demo.tgz]}
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	app, err := objects.NewApplication(settings, func(string) (*action.Configuration, error) {
		return &action.Configuration{RESTClientGetter: settings.RESTClientGetter()}, nil
	}, nil, false)
	if err != nil {
		t.Fatal(err)
	}

	h := &HelmHandler{Contexted: &Contexted{Data: &objects.DataLayer{StatusInfo: &objects.StatusInfo{}}}}
	router := gin.New()
	router.GET("/latestver", func(c *gin.Context) {
		c.Set(APP, app)
		h.RepoLatestVer(c)
	})

	for _, name := range []string{"demo", "tagged"} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/latestver?name="+name, nil))
			var got []RepoChartElement
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("status %d: %v", w.Code, err)
			}
			if len(got) != 1 || got[0].Version != "1.10.0" || got[0].Repository != "upstream" {
				t.Fatalf("expected 1.10.0 from upstream, got %+v", got)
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

func TestHandleGetSectionNotesWithoutInfo(t *testing.T) {
	h := &HelmHandler{}
	rel := objects.NewRelease(nil, &release.Release{Name: "demo", Info: nil}, nil, "default")
	got, err := h.handleGetSection(rel, "notes", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("expected empty notes, got %q", got)
	}
}

func TestHandleGetSectionValuesKeepsLargeNumbers(t *testing.T) {
	// Helm stores the release as JSON
	rel := new(release.Release)
	err := json.Unmarshal([]byte(`{
		"config": {"runAsUser": 1000650000},
		"chart": {"metadata": {"name": "demo"}, "values": {"maxSize": 1000000}}
	}`), rel)
	if err != nil {
		t.Fatal(err)
	}

	h := &HelmHandler{}
	for userDefined, want := range map[bool]string{
		true:  "runAsUser: 1000650000\n",
		false: "maxSize: 1000000\nrunAsUser: 1000650000\n",
	} {
		got, err := h.handleGetSection(&objects.Release{Orig: rel}, "values", nil, userDefined)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("userDefined=%v: got %q, want %q", userDefined, got, want)
		}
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

type countingHistoryDriver struct {
	*driver.Memory
	queries int
}

func (d *countingHistoryDriver) Query(labels map[string]string) ([]*release.Release, error) {
	d.queries++
	if labels["name"] == "empty" {
		return nil, nil
	}
	revs, err := d.Memory.Query(labels)
	// Keep the latest revision first regardless of the memory driver's ordering.
	sort.Slice(revs, func(i, j int) bool { return revs[i].Version > revs[j].Version })
	return revs, err
}

func TestRevisionRequestsReadHistoryOnce(t *testing.T) {
	d := &countingHistoryDriver{Memory: driver.NewMemory()}
	store := storage.Init(d)
	add := func(version int, manifest string) {
		t.Helper()
		if err := store.Create(&release.Release{
			Name: "demo", Namespace: "target", Version: version, Manifest: manifest,
			Info: &release.Info{Status: release.StatusDeployed},
		}); err != nil {
			t.Fatal(err)
		}
	}
	add(3, "third\n")
	add(1, "first\n")

	var namespace string
	app := &objects.Application{Releases: &objects.Releases{
		HelmConfig: func(ns string) (*action.Configuration, error) {
			namespace = ns
			return &action.Configuration{
				Releases:   store,
				KubeClient: &kubefake.PrintingKubeClient{},
				Log:        t.Logf,
			}, nil
		},
	}}
	h := &HelmHandler{Contexted: &Contexted{}}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set(APP, app) })
	router.GET("/:ns/:name/history", h.History)
	router.GET("/:ns/:name/:section", h.GetInfoSection)

	get := func(path string, status int) string {
		t.Helper()
		namespace = ""
		d.queries = 0
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/storage/"+path, nil))
		if w.Code != status || d.queries != 1 || namespace != "storage" {
			t.Fatalf("%s: status %d, queries %d, namespace %q, body %s", path, w.Code, d.queries, namespace, w.Body)
		}
		if cached := w.Header().Get("Cache-Control") != ""; cached != strings.Contains(path, "?revision=") {
			t.Errorf("%s: unexpected Cache-Control %q", path, w.Header().Get("Cache-Control"))
		}
		return w.Body.String()
	}

	var history []HistoryElement
	if err := json.Unmarshal([]byte(get("demo/history", http.StatusOK)), &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Revision != 1 || history[1].Revision != 3 {
		t.Fatalf("unexpected history: %+v", history)
	}
	for _, tc := range []struct{ query, want string }{
		{"", "third\n"},
		{"?revision=0", "third\n"},
		{"?revision=1", "first\n"},
	} {
		if got := get("demo/manifests"+tc.query, http.StatusOK); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.query, got, tc.want)
		}
	}
	diff := get("demo/manifests?revision=3&revisionDiff=1", http.StatusOK)
	if !strings.Contains(diff, "-first\n+third\n") {
		t.Errorf("expected diff from 1 to 3, got %q", diff)
	}
	get("demo/manifests?revision=2", http.StatusInternalServerError)
	get("missing/history", http.StatusBadRequest)
	get("empty/history", http.StatusBadRequest)
	get("empty/manifests", http.StatusBadRequest)

	add(4, "fourth\n")
	if got := get("demo/manifests", http.StatusOK); got != "fourth\n" {
		t.Errorf("expected new revision, got %q", got)
	}
}

func TestRunTestsReturnsTheLogsOfAFailedTest(t *testing.T) {
	const podLog = "expected \"200\"\ngot \"502\"\n"
	hasLog := true
	cluster := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hasLog || r.URL.Path != "/api/v1/namespaces/default/pods/smoke/log" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, podLog)
	}))
	defer cluster.Close()
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "none"))
	flags := genericclioptions.NewConfigFlags(false)
	flags.APIServer = &cluster.URL

	kubeClient := &kubefake.FailingKubeClient{PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard}}
	config := &action.Configuration{
		RESTClientGetter: flags,
		KubeClient:       kubeClient,
		Releases:         storage.Init(driver.NewMemory()),
		Log:              t.Logf,
	}
	if err := config.Releases.Create(&release.Release{
		Name: "rel", Namespace: "default", Version: 1,
		Info:  &release.Info{Status: release.StatusDeployed},
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: "demo", Version: "0.1.0"}},
		Hooks: []*release.Hook{{
			Name: "smoke", Kind: "Pod", Events: []release.HookEvent{release.HookTest},
			Manifest: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: smoke\n",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	app := &objects.Application{Releases: &objects.Releases{
		Namespaces: []string{"default"},
		Settings:   cli.New(),
		HelmConfig: func(string) (*action.Configuration, error) { return config, nil },
	}}
	runTests := func() (int, string, []*gin.Error) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
		c.Params = gin.Params{{Key: "ns", Value: "default"}, {Key: "name", Value: "rel"}}
		c.Set(APP, app)
		(&HelmHandler{Contexted: &Contexted{}}).RunTests(c)
		return w.Code, w.Body.String(), c.Errors
	}

	logs := "POD LOGS: smoke\n" + podLog + "\n"
	if code, body, _ := runTests(); code != http.StatusOK || body != logs {
		t.Errorf("passed test: got %d %q, want 200 %q", code, body, logs)
	}

	kubeClient.WatchUntilReadyError = errors.New("pod smoke failed")
	code, body, _ := runTests()
	if code != http.StatusInternalServerError || !strings.Contains(body, "pod smoke failed") || !strings.HasSuffix(body, "\n\n"+logs) {
		t.Errorf("failed test: got %d %q, want 500 with the error and %q", code, body, logs)
	}

	// Without logs, such as when the image can't be pulled, the error remains
	hasLog = false
	if code, body, errs := runTests(); code != http.StatusInternalServerError || body != "" || len(errs) != 1 || !strings.Contains(errs[0].Error(), "pod smoke failed") {
		t.Errorf("failed test without logs: got %d %q, errors %v", code, body, errs)
	}
}
