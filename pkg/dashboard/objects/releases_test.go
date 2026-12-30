package objects

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"gotest.tools/v3/assert"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	fakeKubeClient *kubefake.PrintingKubeClient
	fakeStorage    *storage.Storage
)

func fakeHelmNSConfigGetter(ns string) (*action.Configuration, error) {
	return &action.Configuration{
		KubeClient: fakeKubeClient,
		Releases:   fakeStorage,
	}, nil
}

func TestListReleases(t *testing.T) {
	fakeStorage = storage.Init(driver.NewMemory())
	err := fakeStorage.Create(&release.Release{
		Name: "release1",
		Info: &release.Info{
			Status: release.StatusDeployed,
		},
	})
	assert.NilError(t, err)
	err = fakeStorage.Create(&release.Release{
		Name: "release2",
		Info: &release.Info{
			Status: release.StatusDeployed,
		},
	})
	assert.NilError(t, err)
	err = fakeStorage.Create(&release.Release{
		Name: "release3",
		Info: &release.Info{
			Status: release.StatusDeployed,
		},
	})
	assert.NilError(t, err)
	err = fakeStorage.Create(&release.Release{
		Name: "release4",
		Info: &release.Info{
			Status: release.StatusDeployed,
		},
	})
	assert.NilError(t, err)
	err = fakeStorage.Create(&release.Release{
		Name: "release5",
		Info: &release.Info{
			Status: release.StatusDeployed,
		},
	})
	assert.NilError(t, err)

	releases := &Releases{
		Namespaces: []string{"testNamespace"},
		HelmConfig: fakeHelmNSConfigGetter,
		mx:         sync.Mutex{},
	}

	res, err := releases.List()
	assert.NilError(t, err)

	assert.Equal(t, len(res), 5)
	assert.Equal(t, res[0].Orig.Name, "release1")
	assert.Equal(t, res[1].Orig.Name, "release2")
	assert.Equal(t, res[2].Orig.Name, "release3")
	assert.Equal(t, res[3].Orig.Name, "release4")
	assert.Equal(t, res[4].Orig.Name, "release5")
}

func TestReleaseHelmStorageNamespace(t *testing.T) {
	rel := NewRelease(fakeHelmNSConfigGetter, &release.Release{
		Name:      "educates-contour",
		Namespace: "projectcontour",
	}, nil, "educates")

	assert.Equal(t, rel.helmStorageNamespace(), "educates")

	fallback := NewRelease(fakeHelmNSConfigGetter, &release.Release{
		Name:      "plain",
		Namespace: "default",
	}, nil, "")
	assert.Equal(t, fallback.helmStorageNamespace(), "default")
}

func TestListReleases_RepeatedListingOrder(t *testing.T) {
	fakeStorage = storage.Init(driver.NewMemory())
	for i := 0; i < 5; i++ {
		err := fakeStorage.Create(&release.Release{
			Name: fmt.Sprintf("release-%d", i),
			Info: &release.Info{
				Status: release.StatusDeployed,
			},
		})
		assert.NilError(t, err)
	}

	releases := &Releases{
		Namespaces: []string{"ns-z", "ns-a", "ns-m", "ns-b", "ns-y", "ns-c", "ns-x", "ns-d"},
		HelmConfig: fakeHelmNSConfigGetter,
	}

	var baseline []string
	for attempt := 0; attempt < 25; attempt++ {
		res, err := releases.List()
		assert.NilError(t, err)
		assert.Equal(t, len(res), 40)

		keys := make([]string, len(res))
		for i, r := range res {
			keys[i] = fmt.Sprintf("%s/%s", r.Orig.Name, r.StorageNamespace)
		}
		if attempt == 0 {
			baseline = keys
			continue
		}
		assert.DeepEqual(t, keys, baseline)
	}
}

func TestListReleases_StorageNamespace(t *testing.T) {
	fakeStorage = storage.Init(driver.NewMemory())
	err := fakeStorage.Create(&release.Release{
		Name:      "educates-contour",
		Namespace: "projectcontour",
		Info: &release.Info{
			Status: release.StatusDeployed,
		},
	})
	assert.NilError(t, err)

	releases := &Releases{
		Namespaces: []string{"educates"},
		HelmConfig: fakeHelmNSConfigGetter,
	}

	res, err := releases.List()
	assert.NilError(t, err)
	assert.Equal(t, len(res), 1)
	assert.Equal(t, res[0].Orig.Name, "educates-contour")
	assert.Equal(t, res[0].Orig.Namespace, "projectcontour")
	assert.Equal(t, res[0].StorageNamespace, "educates")
	assert.Equal(t, res[0].helmStorageNamespace(), "educates")
}

func TestListReleases_DefaultAllNamespaces(t *testing.T) {
	fakeStorage = storage.Init(driver.NewMemory())
	err := fakeStorage.Create(&release.Release{
		Name:      "test-release",
		Namespace: "default",
		Version:   1,
		Info: &release.Info{
			Status: release.StatusDeployed,
		},
	})
	assert.NilError(t, err)

	releases := &Releases{
		Namespaces: []string{""},
		HelmConfig: fakeHelmNSConfigGetter,
	}

	res, err := releases.List()
	assert.NilError(t, err)
	assert.Equal(t, len(res), 1)
	assert.Equal(t, res[0].Orig.Name, "test-release")
	assert.Equal(t, res[0].Orig.Namespace, "default")
	assert.Equal(t, res[0].helmStorageNamespace(), "default")
}

func TestExtractSecretStorageNamespaces(t *testing.T) {
	secrets := []corev1.Secret{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sh.helm.release.v1.redis.v1",
				Namespace: "team-a",
				Labels:    map[string]string{"name": "redis", "version": "1", "owner": "helm"},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sh.helm.release.v1.redis.v2",
				Namespace: "team-a",
				Labels:    map[string]string{"name": "redis", "version": "2", "owner": "helm"},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sh.helm.release.v1.redis.v1",
				Namespace: "team-b",
				Labels:    map[string]string{"name": "redis", "version": "1", "owner": "helm"},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sh.helm.release.v1.app.v1",
				Namespace: "storage-ns",
				Labels:    map[string]string{"name": "app", "version": "1", "owner": "helm"},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "empty-ns",
				Namespace: "",
			},
		},
	}

	res := ExtractSecretStorageNamespaces(secrets)
	assert.DeepEqual(t, res, []string{"storage-ns", "team-a", "team-b"})
}

func TestExtractConfigMapStorageNamespaces(t *testing.T) {
	cms := []corev1.ConfigMap{
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sh.helm.release.v1.db.v1",
				Namespace: "production",
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sh.helm.release.v1.db.v2",
				Namespace: "production",
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "sh.helm.release.v1.frontend.v1",
				Namespace: "staging",
			},
		},
	}

	res := ExtractConfigMapStorageNamespaces(cms)
	assert.DeepEqual(t, res, []string{"production", "staging"})
}

func TestByNameHelmConfigErrorIncludesNamespace(t *testing.T) {
	wantErr := errors.New("config unavailable")
	releases := &Releases{
		HelmConfig: func(ns string) (*action.Configuration, error) {
			return nil, wantErr
		},
	}

	_, err := releases.ByName("lookup-ns", "demo")
	if err == nil {
		t.Fatal("expected error when helm config getter fails")
	}
	if !strings.Contains(err.Error(), "lookup-ns") {
		t.Fatalf("error %q does not include lookup namespace", err.Error())
	}
}

func TestRestoreChartRequiresChart(t *testing.T) {
	rel := NewRelease(fakeHelmNSConfigGetter, &release.Release{
		Name:      "broken",
		Namespace: "default",
		Chart:     nil,
	}, cli.New(), "default")

	_, err := rel.Upgrade("", "", true, false, nil)
	if err == nil {
		t.Fatal("expected error when chart cannot be restored")
	}
	if !strings.Contains(err.Error(), "failed to revive chart") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRestoreChartNilMetadata(t *testing.T) {
	rel := NewRelease(fakeHelmNSConfigGetter, &release.Release{
		Name:      "broken",
		Namespace: "default",
		Chart: &chart.Chart{
			Metadata: nil,
			Values:   map[string]interface{}{},
		},
	}, cli.New(), "default")

	_, err := rel.restoreChart()
	if err == nil {
		t.Fatal("expected error when chart metadata is missing")
	}
}

func TestUpgradeWithoutChartKeepsFiles(t *testing.T) {
	fakeKubeClient = &kubefake.PrintingKubeClient{Out: io.Discard}
	fakeStorage = storage.Init(driver.NewMemory())
	// the memory driver keeps the chart as it is, a release in the cluster has no Raw either
	err := fakeStorage.Create(&release.Release{
		Name:      "app",
		Namespace: "default",
		Version:   1,
		Info:      &release.Info{Status: release.StatusDeployed},
		Chart: &chart.Chart{
			Metadata: &chart.Metadata{APIVersion: "v2", Name: "app", Version: "0.1.0"},
			Templates: []*chart.File{{
				Name: "templates/cm.yaml",
				Data: []byte("kind: ConfigMap\ndata:\n  {{- (.Files.Glob \"conf/*\").AsConfig | nindent 2 }}\n"),
			}},
			Files: []*chart.File{{Name: "conf/app.conf", Data: []byte("port=8080")}},
		},
	})
	assert.NilError(t, err)

	hc := func(ns string) (*action.Configuration, error) {
		return &action.Configuration{
			KubeClient:   fakeKubeClient,
			Releases:     fakeStorage,
			Capabilities: chartutil.DefaultCapabilities,
			Log:          t.Logf,
		}, nil
	}
	releases := &Releases{HelmConfig: hc, Settings: cli.New()}
	rel, err := releases.ByName("default", "app")
	assert.NilError(t, err)

	res, err := rel.Upgrade("", "", false, false, map[string]interface{}{"replicas": 2})
	assert.NilError(t, err)
	assert.Assert(t, strings.Contains(res.Manifest, "app.conf: port=8080"), res.Manifest)
	assert.Equal(t, len(res.Chart.Files), 1)
}

func TestUpgradeWithoutChartSkipsDisabledDependencies(t *testing.T) {
	fakeKubeClient = &kubefake.PrintingKubeClient{Out: io.Discard}
	fakeStorage = storage.Init(driver.NewMemory())
	// Helm removes a disabled dependency from the metadata, but keeps requirements.yaml in Files
	err := fakeStorage.Create(&release.Release{
		Name:      "app",
		Namespace: "default",
		Version:   1,
		Info:      &release.Info{Status: release.StatusDeployed},
		Chart: &chart.Chart{
			Metadata:  &chart.Metadata{APIVersion: "v1", Name: "app", Version: "0.1.0"},
			Templates: []*chart.File{{Name: "templates/cm.yaml", Data: []byte("kind: ConfigMap\n")}},
			Files: []*chart.File{
				{Name: "requirements.yaml", Data: []byte("dependencies:\n- name: db\n  version: 1.0.0\n  repository: http://127.0.0.1:1\n  condition: db.enabled\n")},
				{Name: "requirements.lock", Data: []byte("dependencies:\n- name: db\n  version: 1.0.0\n  repository: http://127.0.0.1:1\n")},
			},
		},
	})
	assert.NilError(t, err)

	hc := func(ns string) (*action.Configuration, error) {
		return &action.Configuration{
			KubeClient:   fakeKubeClient,
			Releases:     fakeStorage,
			Capabilities: chartutil.DefaultCapabilities,
			Log:          t.Logf,
		}, nil
	}
	releases := &Releases{HelmConfig: hc, Settings: cli.New()}
	rel, err := releases.ByName("default", "app")
	assert.NilError(t, err)

	_, err = rel.Upgrade("", "", false, false, map[string]interface{}{"db": map[string]interface{}{"enabled": false}})
	assert.NilError(t, err)
}
