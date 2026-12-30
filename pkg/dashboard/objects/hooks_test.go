package objects

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/kube"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/cli-runtime/pkg/genericclioptions"
)

// hookKubeClient calls onHook when Helm starts to wait for a hook.
type hookKubeClient struct {
	kubefake.PrintingKubeClient
	onHook func(timeout time.Duration) error
}

func (c *hookKubeClient) WatchUntilReady(_ kube.ResourceList, timeout time.Duration) error {
	return c.onHook(timeout)
}

// newReleasesWithHook returns Releases and the path of a chart that has one hook for every operation.
func newReleasesWithHook(t *testing.T, onHook func(timeout time.Duration) error) (*Releases, string) {
	t.Helper()

	chartDir := t.TempDir()
	assert.NilError(t, os.WriteFile(filepath.Join(chartDir, "Chart.yaml"), []byte("apiVersion: v2\nname: hooked\nversion: 0.1.0\n"), 0644))
	assert.NilError(t, os.Mkdir(filepath.Join(chartDir, "templates"), 0755))
	assert.NilError(t, os.WriteFile(filepath.Join(chartDir, "templates", "hook.yaml"), []byte(`apiVersion: v1
kind: Pod
metadata:
  name: hook
  annotations:
    helm.sh/hook: pre-install,pre-upgrade,pre-rollback,pre-delete,test
`), 0644))

	noCluster := "http://127.0.0.1:1"
	flags := genericclioptions.NewConfigFlags(false)
	flags.APIServer = &noCluster
	config := &action.Configuration{
		RESTClientGetter: flags,
		KubeClient:       &hookKubeClient{PrintingKubeClient: kubefake.PrintingKubeClient{Out: io.Discard}, onHook: onHook},
		Releases:         storage.Init(driver.NewMemory()),
		Capabilities:     chartutil.DefaultCapabilities,
		Log:              t.Logf,
	}
	return &Releases{
		Namespaces: []string{"default"},
		Settings:   cli.New(),
		HelmConfig: func(string) (*action.Configuration, error) { return config, nil },
	}, chartDir
}

func TestOperationsLimitTheWaitForHooks(t *testing.T) {
	var timeouts []time.Duration
	var hookErr error
	releases, chartDir := newReleasesWithHook(t, func(timeout time.Duration) error {
		timeouts = append(timeouts, timeout)
		return hookErr
	})

	_, err := releases.Install("default", "rel", chartDir, "", false, nil)
	assert.NilError(t, err)
	rel, err := releases.ByName("default", "rel")
	assert.NilError(t, err)
	_, err = rel.Upgrade(chartDir, "", false, false, nil)
	assert.NilError(t, err)
	assert.NilError(t, rel.Rollback(1))
	hookErr = errors.New("test failed")
	_, err = rel.RunTests()
	assert.ErrorContains(t, err, "test failed")
	hookErr = nil
	assert.NilError(t, rel.Uninstall())

	limit := 5 * time.Minute
	assert.DeepEqual(t, timeouts, []time.Duration{limit, limit, limit, limit, limit})
}

func TestListReleasesDuringInstall(t *testing.T) {
	hookStarted, finishHook := make(chan struct{}), make(chan struct{})
	releases, chartDir := newReleasesWithHook(t, func(time.Duration) error {
		close(hookStarted)
		<-finishHook
		return nil
	})

	installed := make(chan error, 1)
	go func() {
		_, err := releases.Install("default", "rel", chartDir, "", false, nil)
		installed <- err
	}()
	select {
	case <-hookStarted:
	case err := <-installed:
		t.Fatalf("install ended before its hook: %v", err)
	}

	listed := make(chan []*Release, 1)
	go func() {
		found, err := releases.List()
		assert.Check(t, err)
		listed <- found
	}()
	select {
	case found := <-listed:
		assert.Equal(t, len(found), 1)
		assert.Equal(t, found[0].Orig.Info.Status, release.StatusPendingInstall)
	case <-time.After(5 * time.Second):
		t.Error("the list waits for the install")
	}

	close(finishHook)
	assert.NilError(t, <-installed)
}
