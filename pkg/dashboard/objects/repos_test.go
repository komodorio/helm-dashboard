package objects

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
)

const (
	validRepositoryConfigPath                    = "./testdata/repositories.yaml"
	invalidCacheFileRepositoryConfigPath         = "./testdata/repositories-invalid-cache-file.yaml"
	invalidMalformedManifestRepositoryConfigPath = "./testdata/repositories-malformed-manifest.yaml"
)

func initRepository(t *testing.T, filePath string, devel bool) *Repositories {
	t.Helper()

	settings := cli.New()

	fname, err := os.CreateTemp("", "repo-*.yaml")
	if err != nil {
		t.Fatal(err)
	}

	input, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(fname.Name(), input, 0644)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		err := os.Remove(fname.Name())
		if err != nil {
			t.Fatal(err)
		}
	})

	vc, err := versionConstaint(devel)
	if err != nil {
		t.Fatal(err)
	}

	// Sets the repository file path
	settings.RepositoryConfig = fname.Name()
	settings.RepositoryCache = path.Dir(filePath)

	testRepository := &Repositories{
		Settings:          settings,
		HelmConfig:        &action.Configuration{}, // maybe use copy of getFakeHelmConfig from api_test.go
		versionConstraint: vc,
		LocalCharts:       []string{"../../../charts/helm-dashboard"},
	}

	return testRepository
}

func TestFlow(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, false)

	// initial list
	repos, err := testRepository.List()
	assert.NilError(t, err)
	assert.Equal(t, len(repos), 5)

	testRepoName := "TEST"
	testRepoUrl := "https://helm.github.io/examples"

	// add repo
	err = testRepository.Add(testRepoName, testRepoUrl, "", "")
	assert.NilError(t, err)

	// get repo
	r, err := testRepository.Get(testRepoName)
	assert.NilError(t, err)
	assert.Equal(t, r.URL(), testRepoUrl)

	// update repo
	err = r.Update()
	assert.NilError(t, err)

	// list charts
	c, err := r.Charts()
	assert.NilError(t, err)

	// contains chart
	c, err = testRepository.Containing(c[0].Name)
	assert.NilError(t, err)

	// chart by name from repo
	c, err = r.ByName(c[0].Name)
	assert.NilError(t, err)

	// get chart values
	v, err := testRepository.GetChartValues(r.Name()+"/"+c[0].Name, c[0].Version)
	assert.NilError(t, err)
	assert.Assert(t, v != "")

	// delete added
	err = testRepository.Delete(testRepoName)
	assert.NilError(t, err)

	// final list
	repos, err = testRepository.List()
	assert.NilError(t, err)
	assert.Equal(t, len(repos), 5)
}

func TestRepository_Charts_DevelDisabled(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, false)

	r, err := testRepository.Get("testing")
	if err != nil {
		t.Fatal(err)
	}

	charts, err := r.Charts()
	if err != nil {
		t.Fatal(err)
	}

	// Total charts in ./testdata/testing-index.yaml = 4
	// Excluded charts = 2 (1 has invalid version, 1 has only dev version)
	// Included charts = 2 (2 stable versions)
	expectedCount := 2
	if len(charts) != expectedCount {
		t.Fatalf("Wrong charts count: %d, expected: %d", len(charts), expectedCount)
	}
}

func TestRepository_Charts_DevelEnabled(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, true)

	r, err := testRepository.Get("testing")
	if err != nil {
		t.Fatal(err)
	}

	charts, err := r.Charts()
	if err != nil {
		t.Fatal(err)
	}

	// Total charts in ./testdata/testing-index.yaml = 4
	// Excluded charts = 1 (1 has invalid version)
	// Included charts = 3 (2 stable versions, 1 has only dev version)
	expectedCount := 3
	if len(charts) != expectedCount {
		t.Fatalf("Wrong charts count: %d, expected: %d", len(charts), expectedCount)
	}
}

func TestRepository_Charts_InvalidCacheFile(t *testing.T) {
	testRepository := initRepository(t, invalidCacheFileRepositoryConfigPath, false)

	r, err := testRepository.Get("non-existing")
	if err != nil {
		t.Fatal(err)
	}

	_, err = r.Charts()
	if err == nil {
		t.Fatalf("Expected error for invalid cache file path, got nil")
	}
}

func TestRepositories_Containing_DevelDisable(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, false)

	chartVersions, err := testRepository.Containing("alpine")
	if err != nil {
		t.Fatal(err)
	}

	// Total versions of chart alpine in ./testdata/testing-index.yaml = 3
	// Excluded charts = 1 (1 dev version)
	// Included charts = 2 (2 stable versions)
	expectedCount := 2
	if len(chartVersions) != expectedCount {
		t.Fatalf("Wrong charts versions count: %d, expected: %d", len(chartVersions), expectedCount)
	}

}

func TestRepositories_Containing_DevelEnabled(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, true)

	chartVersions, err := testRepository.Containing("alpine")
	if err != nil {
		t.Fatal(err)
	}

	// Total versions of chart alpine in ./testdata/testing-index.yaml = 3
	// Excluded charts = 0
	// Included charts = 3 (2 stable versions, 1 dev version)
	expectedCount := 3
	if len(chartVersions) != expectedCount {
		t.Fatalf("Wrong charts versions count: %d, expected: %d", len(chartVersions), expectedCount)
	}

}

func TestRepositories_Containing_DevelDisable_OnlyDevVersionsOfChartAvailable(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, false)

	chartVersions, err := testRepository.Containing("traefik")
	if err != nil {
		t.Fatal(err)
	}

	// Total versions of chart traefik in ./testdata/testing-index.yaml = 1
	// Excluded charts = 1 (1 dev version)
	// Included charts = 0
	expectedCount := 0
	if len(chartVersions) != expectedCount {
		t.Fatalf("Wrong charts versions count: %d, expected: %d", len(chartVersions), expectedCount)
	}

}

func TestRepositories_Containing_DevelEnabled_OnlyDevVersionsOfChartAvailable(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, true)

	chartVersions, err := testRepository.Containing("traefik")
	if err != nil {
		t.Fatal(err)
	}

	// Total versions of chart traefik in ./testdata/testing-index.yaml = 1
	// Excluded charts = 0
	// Included charts = 1 (1 dev version)
	expectedCount := 1
	if len(chartVersions) != expectedCount {
		t.Fatalf("Wrong charts versions count: %d, expected: %d", len(chartVersions), expectedCount)
	}

}

func TestRepositories_Containing_DevelDisable_InvalidChartVersion(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, false)

	chartVersions, err := testRepository.Containing("rabbitmq")
	if err != nil {
		t.Fatal(err)
	}

	// Total versions of chart rabbitmq in ./testdata/testing-index.yaml = 1
	// Excluded charts = 1 (1 invalid version)
	// Included charts = 0
	expectedCount := 0
	if len(chartVersions) != expectedCount {
		t.Fatalf("Wrong charts versions count: %d, expected: %d", len(chartVersions), expectedCount)
	}

}

func TestRepositories_Containing_DevelEnabled_InvalidChartVersion(t *testing.T) {
	testRepository := initRepository(t, validRepositoryConfigPath, true)

	chartVersions, err := testRepository.Containing("rabbitmq")
	if err != nil {
		t.Fatal(err)
	}

	// Total versions of chart rabbitmq in ./testdata/testing-index.yaml = 1
	// Excluded charts = 1 (1 invalid version)
	// Included charts = 0
	expectedCount := 0
	if len(chartVersions) != expectedCount {
		t.Fatalf("Wrong charts versions count: %d, expected: %d", len(chartVersions), expectedCount)
	}

}

func TestRepositories_Containing_MalformedRepositoryConfigFile(t *testing.T) {
	testRepository := initRepository(t, invalidMalformedManifestRepositoryConfigPath, false)

	_, err := testRepository.Containing("alpine")
	if err == nil {
		t.Fatalf("Expected error for malformed RepositoryConfig file, got nil")
	}
}

func TestSeedPreconfigured(t *testing.T) {
	indexBytes, err := os.ReadFile("./testdata/testing-index.yaml")
	assert.NilError(t, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/index.yaml") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-yaml")
		_, _ = w.Write(indexBytes)
	}))
	t.Cleanup(srv.Close)

	t.Run("happy path", func(t *testing.T) {
		t.Setenv("HELM_CACHE_HOME", t.TempDir())
		testRepository := initRepository(t, validRepositoryConfigPath, false)
		testRepository.Settings.RepositoryCache = t.TempDir()

		seedFile := filepath.Join(t.TempDir(), "repositories.yaml")
		content := "repositories:\n" +
			"  - name: \"komodor\"\n" +
			"    url: \"" + srv.URL + "\"\n" +
			"  - name: \"argo\"\n" +
			"    url: \"" + srv.URL + "/argo\"\n" +
			"    username: \"alice\"\n" +
			"    password: \"secret\"\n"
		assert.NilError(t, os.WriteFile(seedFile, []byte(content), 0600))

		assert.NilError(t, testRepository.SeedFromFile(seedFile))

		r1, err := testRepository.Get("komodor")
		assert.NilError(t, err)
		assert.Equal(t, r1.URL(), srv.URL)

		r2, err := testRepository.Get("argo")
		assert.NilError(t, err)
		assert.Equal(t, r2.URL(), srv.URL+"/argo")
	})

	t.Run("already present skipped", func(t *testing.T) {
		t.Setenv("HELM_CACHE_HOME", t.TempDir())
		testRepository := initRepository(t, validRepositoryConfigPath, false)
		testRepository.Settings.RepositoryCache = t.TempDir()

		seedFile := filepath.Join(t.TempDir(), "repositories.yaml")
		content := "repositories:\n" +
			"  - name: \"charts\"\n" +
			"    url: \"" + srv.URL + "/other\"\n" +
			"  - name: \"localnew\"\n" +
			"    url: \"" + srv.URL + "\"\n"
		assert.NilError(t, os.WriteFile(seedFile, []byte(content), 0600))

		assert.NilError(t, testRepository.SeedFromFile(seedFile))

		existing, err := testRepository.Get("charts")
		assert.NilError(t, err)
		assert.Equal(t, existing.URL(), "https://charts.helm.sh/stable")

		added, err := testRepository.Get("localnew")
		assert.NilError(t, err)
		assert.Equal(t, added.URL(), srv.URL)
	})

	t.Run("rejected entry does not abort rest", func(t *testing.T) {
		t.Setenv("HELM_CACHE_HOME", t.TempDir())
		testRepository := initRepository(t, validRepositoryConfigPath, false)
		testRepository.Settings.RepositoryCache = t.TempDir()

		seedFile := filepath.Join(t.TempDir(), "repositories.yaml")
		content := "repositories:\n" +
			"  - name: \"bad-auth\"\n" +
			"    url: \"" + srv.URL + "\"\n" +
			"    username: \"useronly\"\n" +
			"    password: \"\"\n" +
			"  - name: \"valid-after\"\n" +
			"    url: \"" + srv.URL + "\"\n"
		assert.NilError(t, os.WriteFile(seedFile, []byte(content), 0600))

		assert.NilError(t, testRepository.SeedFromFile(seedFile))

		_, err := testRepository.Get("bad-auth")
		assert.Assert(t, err != nil)

		added, err := testRepository.Get("valid-after")
		assert.NilError(t, err)
		assert.Equal(t, added.URL(), srv.URL)
	})

	t.Run("duplicate name in file", func(t *testing.T) {
		t.Setenv("HELM_CACHE_HOME", t.TempDir())
		testRepository := initRepository(t, validRepositoryConfigPath, false)
		testRepository.Settings.RepositoryCache = t.TempDir()

		seedFile := filepath.Join(t.TempDir(), "repositories.yaml")
		content := "repositories:\n" +
			"  - name: \"dup\"\n" +
			"    url: \"" + srv.URL + "/first\"\n" +
			"  - name: \"dup\"\n" +
			"    url: \"" + srv.URL + "/second\"\n"
		assert.NilError(t, os.WriteFile(seedFile, []byte(content), 0600))

		assert.NilError(t, testRepository.SeedFromFile(seedFile))

		dup, err := testRepository.Get("dup")
		assert.NilError(t, err)
		assert.Equal(t, dup.URL(), srv.URL+"/first")
	})

	t.Run("missing and malformed files return error", func(t *testing.T) {
		testRepository := initRepository(t, validRepositoryConfigPath, false)

		err := testRepository.SeedFromFile(filepath.Join(t.TempDir(), "does-not-exist.yaml"))
		assert.Assert(t, err != nil)

		malformed := filepath.Join(t.TempDir(), "malformed.yaml")
		assert.NilError(t, os.WriteFile(malformed, []byte("repositories: ["), 0600))
		err = testRepository.SeedFromFile(malformed)
		assert.Assert(t, err != nil)
	})
}

func TestAddUsesConfiguredRepositoryCache(t *testing.T) {
	indexBytes, err := os.ReadFile("./testdata/testing-index.yaml")
	assert.NilError(t, err)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(indexBytes)
	}))
	t.Cleanup(srv.Close)

	// as with HELM_REPOSITORY_CACHE set: the cache is not under HELM_CACHE_HOME
	t.Setenv("HELM_CACHE_HOME", t.TempDir())
	testRepository := initRepository(t, validRepositoryConfigPath, false)
	testRepository.Settings.RepositoryCache = t.TempDir()

	assert.NilError(t, testRepository.Add("custom-cache", srv.URL, "", ""))

	added, err := testRepository.Get("custom-cache")
	assert.NilError(t, err)
	charts, err := added.Charts()
	assert.NilError(t, err)
	assert.Assert(t, len(charts) > 0)
}
