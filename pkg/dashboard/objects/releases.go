package objects

import (
	"bytes"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/joomcode/errorx"
	"github.com/pkg/errors"
	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/downloader"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	v1 "k8s.io/apimachinery/pkg/apis/testapigroup/v1"
)

// operationTimeout limits how long Helm waits for each hook. It is the default of the --timeout flag of the helm command,
// without a timeout Helm waits forever.
const operationTimeout = 5 * time.Minute

type Releases struct {
	Namespaces []string
	HelmConfig HelmNSConfigGetter
	Settings   *cli.EnvSettings
	K8s        *K8s
	mx         sync.Mutex
}

func (a *Releases) List() ([]*Release, error) {
	a.mx.Lock()
	defer a.mx.Unlock()

	targetNamespaces := a.Namespaces
	clusterWide := len(a.Namespaces) == 1 && a.Namespaces[0] == ""

	if clusterWide && a.K8s != nil {
		driver := os.Getenv("HELM_DRIVER")
		storageNSs, lookupErr := a.K8s.GetReleaseStorageNamespaces(driver)
		if lookupErr != nil {
			log.Warnf("Failed to query release storage metadata cluster-wide, falling back to all-namespaces listing: %v", lookupErr)
		} else if len(storageNSs) > 0 {
			targetNamespaces = storageNSs
			clusterWide = false
		}
	}

	releases := []*Release{}

	if clusterWide {
		hc, err := a.HelmConfig("")
		if err != nil {
			return nil, errorx.Decorate(err, "failed to get helm config for namespace '%s'", "")
		}

		client := action.NewList(hc)
		client.All = true
		client.AllNamespaces = true
		client.Limit = 0
		client.SetStateMask()
		rels, err := client.Run()
		if err != nil {
			return nil, errorx.Decorate(err, "failed to get list of releases")
		}

		for _, r := range rels {
			releases = append(releases, NewRelease(a.HelmConfig, r, a.Settings, r.Namespace))
		}
		sortReleases(releases)
		return releases, nil
	}

	var (
		listEg errgroup.Group
		listMx sync.Mutex
	)
	listEg.SetLimit(8)
	for _, ns := range targetNamespaces {
		ns := ns
		listEg.Go(func() error {
			log.Debugf("Listing releases in namespace: %s", ns)
			hc, err := a.HelmConfig(ns)
			if err != nil {
				return errorx.Decorate(err, "failed to get helm config for namespace '%s'", ns)
			}

			client := action.NewList(hc)
			client.All = true
			client.AllNamespaces = false
			client.Limit = 0
			client.SetStateMask()
			rels, err := client.Run()
			if err != nil {
				return errorx.Decorate(err, "failed to get list of releases")
			}
			found := make([]*Release, 0, len(rels))
			for _, r := range rels {
				found = append(found, NewRelease(a.HelmConfig, r, a.Settings, ns))
			}
			listMx.Lock()
			releases = append(releases, found...)
			listMx.Unlock()
			return nil
		})
	}
	if err := listEg.Wait(); err != nil {
		return nil, err
	}
	sortReleases(releases)
	return releases, nil
}

func sortReleases(releases []*Release) {
	sort.Slice(releases, func(i, j int) bool {
		var nameI, nameJ string
		if releases[i].Orig != nil {
			nameI = releases[i].Orig.Name
		}
		if releases[j].Orig != nil {
			nameJ = releases[j].Orig.Name
		}
		if nameI != nameJ {
			return nameI < nameJ
		}
		return releases[i].StorageNamespace < releases[j].StorageNamespace
	})
}

func (a *Releases) ByName(namespace string, name string) (*Release, error) {
	log.Debugf("Getting release by ns+name: %s/%s", namespace, name)
	hc, err := a.HelmConfig(namespace)
	if err != nil {
		return nil, errorx.Decorate(err, "failed to get helm config for namespace '%s'", namespace)
	}

	client := action.NewGet(hc)
	rel, err := client.Run(name)
	if err != nil {
		return nil, errorx.Decorate(err, "failed to get helm release")
	}

	return NewRelease(a.HelmConfig, rel, a.Settings, namespace), nil
}

func (a *Releases) Install(namespace string, name string, repoChart string, version string, justTemplate bool, values map[string]interface{}) (*release.Release, error) {
	if namespace == "" {
		namespace = a.Settings.Namespace()
	}

	hc, err := a.HelmConfig(namespace)
	if err != nil {
		return nil, errorx.Decorate(err, "failed to get helm config for namespace '%s'", namespace)
	}

	cmd := action.NewInstall(hc)

	cmd.ReleaseName = name
	cmd.CreateNamespace = true
	cmd.Namespace = namespace
	cmd.Version = version
	cmd.Timeout = operationTimeout

	cmd.DryRun = justTemplate
	if cmd.DryRun {
		cmd.DryRunOption = "server"
	}

	chrt, err := locateChart(cmd.ChartPathOptions, repoChart, a.Settings)
	if err != nil {
		return nil, err
	}

	res, err := cmd.Run(chrt, values)
	if err != nil {
		return nil, err
	}

	if !justTemplate {
		log.Infof("Installed new release: %s/%s", namespace, name)
	}

	return res, nil
}

func locateChart(pathOpts action.ChartPathOptions, chart string, settings *cli.EnvSettings) (*chart.Chart, error) {
	// from cmd/helm/install.go and cmd/helm/upgrade.go
	cp, err := pathOpts.LocateChart(chart, settings)
	if err != nil {
		return nil, err
	}

	log.Debugf("Located chart %s: %s\n", chart, cp)

	p := getter.All(settings)

	// Check chart dependencies to make sure all are present in /charts
	chartRequested, err := loader.Load(cp)
	if err != nil {
		return nil, err
	}

	if err := checkIfInstallable(chartRequested); err != nil {
		return nil, err
	}

	registryClient, err := registry.NewClient(
		registry.ClientOptDebug(false),
		registry.ClientOptEnableCache(true),
		//registry.ClientOptWriter(out),
		registry.ClientOptCredentialsFile(settings.RegistryConfig),
	)
	if err != nil {
		return nil, errorx.Decorate(err, "failed to crete helm config object")
	}

	if req := chartRequested.Metadata.Dependencies; req != nil {
		// If CheckDependencies returns an error, we have unfulfilled dependencies.
		// As of Helm 2.4.0, this is treated as a stopping condition:
		// https://github.com/helm/helm/issues/2209
		if err := action.CheckDependencies(chartRequested, req); err != nil {
			err = errorx.Decorate(err, "An error occurred while checking for chart dependencies. You may need to run `helm dependency build` to fetch missing dependencies")
			if true { // client.DependencyUpdate
				man := &downloader.Manager{
					Out:              io.Discard,
					ChartPath:        cp,
					Keyring:          pathOpts.Keyring,
					SkipUpdate:       false,
					Getters:          p,
					RepositoryConfig: settings.RepositoryConfig,
					RepositoryCache:  settings.RepositoryCache,
					Debug:            settings.Debug,
					RegistryClient:   registryClient, // added on top of Helm code
				}
				if err := man.Update(); err != nil {
					return nil, err
				}
				// Reload the chart with the updated Chart.lock file.
				if chartRequested, err = loader.Load(cp); err != nil {
					return nil, errorx.Decorate(err, "failed reloading chart after repo update")
				}
			} else {
				return nil, err
			}
		}
	}

	return chartRequested, nil
}

type Release struct {
	Settings          *cli.EnvSettings
	HelmConfig        HelmNSConfigGetter
	Orig              *release.Release
	StorageNamespace  string
	mx                sync.Mutex
	restoredChartPath string
}

func (r *Release) helmStorageNamespace() string {
	if r.StorageNamespace != "" {
		return r.StorageNamespace
	}
	if r.Orig != nil {
		return r.Orig.Namespace
	}
	return ""
}

type ReleaseHistory []*Release

func (a *Releases) History(namespace, name string) (ReleaseHistory, error) {
	hc, err := a.HelmConfig(namespace)
	if err != nil {
		return nil, errorx.Decorate(err, "failed to get helm config for namespace '%s'", namespace)
	}

	revs, err := action.NewHistory(hc).Run(name)
	if err != nil {
		return nil, errorx.Decorate(err, "failed to get helm release")
	}
	if len(revs) == 0 {
		return nil, errorx.Decorate(driver.ErrReleaseNotFound, "failed to get helm release")
	}

	history := make(ReleaseHistory, 0, len(revs))
	for _, rev := range revs {
		history = append(history, NewRelease(a.HelmConfig, rev, a.Settings, namespace))
	}
	return history, nil
}

func (r *Release) History() ([]*Release, error) {
	r.mx.Lock()
	defer r.mx.Unlock()

	releases := Releases{HelmConfig: r.HelmConfig, Settings: r.Settings}
	return releases.History(r.helmStorageNamespace(), r.Orig.Name)
}

func (r *Release) Uninstall() error {
	r.mx.Lock()
	defer r.mx.Unlock()

	hc, err := r.HelmConfig(r.helmStorageNamespace())
	if err != nil {
		return errorx.Decorate(err, "failed to get helm config for namespace '%s'", r.helmStorageNamespace())
	}

	client := action.NewUninstall(hc)
	client.Timeout = operationTimeout
	_, err = client.Run(r.Orig.Name)
	if err != nil {
		return errorx.Decorate(err, "failed to uninstall release")
	}
	return nil
}

func (r *Release) Rollback(toRevision int) error {
	r.mx.Lock()
	defer r.mx.Unlock()

	hc, err := r.HelmConfig(r.helmStorageNamespace())
	if err != nil {
		return errorx.Decorate(err, "failed to get helm config for namespace '%s'", r.helmStorageNamespace())
	}

	client := action.NewRollback(hc)
	client.Version = toRevision
	client.Timeout = operationTimeout
	err = client.Run(r.Orig.Name)
	if err != nil {
		return errorx.Decorate(err, "failed to rollback the release")
	}
	log.Infof("Rolled back %s/%s to %d=>%d", r.Orig.Namespace, r.Orig.Name, r.Orig.Version, toRevision)
	return nil
}

// RunTests returns the logs of the test pods. If a test failed, it returns the
// logs it could get together with the error.
func (r *Release) RunTests() (string, error) {
	r.mx.Lock()
	defer r.mx.Unlock()

	storageNS := r.helmStorageNamespace()
	hc, err := r.HelmConfig(storageNS)
	if err != nil {
		return "", errorx.Decorate(err, "failed to get helm config for namespace '%s'", storageNS)
	}

	client := action.NewReleaseTesting(hc)
	client.Namespace = storageNS
	client.Timeout = operationTimeout

	rel, runErr := client.Run(r.Orig.Name)
	if runErr != nil {
		runErr = errorx.Decorate(runErr, "failed to execute 'helm test' for release '%s'", r.Orig.Name)
	}
	if rel == nil {
		return "", runErr
	}

	var buf bytes.Buffer
	err = client.GetPodLogs(&buf, rel)
	if runErr != nil {
		if err != nil {
			log.Debugf("Failed to get all logs of the failed tests: %+v", err)
		}
		return buf.String(), runErr
	}
	if err != nil {
		return "", errorx.Decorate(err, "failed to fetch logs for 'helm test' command")
	}
	return buf.String(), nil
}

func (r *Release) ParsedManifests() ([]*v1.Carp, error) {
	carps, err := ParseManifests(r.Orig.Manifest)
	if err != nil {
		return nil, err
	}

	for _, carp := range carps {
		if carp.Namespace == "" {
			carp.Namespace = r.Orig.Namespace
		}
	}

	return carps, err
}

func (r *Release) GetRev(revNo int) (*Release, error) {
	if revNo == 0 {
		revNo = r.Orig.Version
	}

	hist, err := r.History()
	if err != nil {
		return nil, errorx.Decorate(err, "failed to get history")
	}

	return ReleaseHistory(hist).GetRev(revNo)
}

func (hist ReleaseHistory) GetRev(revNo int) (*Release, error) {
	var latest *Release
	for _, rev := range hist {
		if revNo == 0 {
			if latest == nil || rev.Orig.Version > latest.Orig.Version {
				latest = rev
			}
		} else if rev.Orig.Version == revNo {
			return rev, nil
		}
	}
	if latest != nil {
		return latest, nil
	}

	return nil, errorx.InternalError.New("No revision found for number %d", revNo)
}

func (r *Release) Upgrade(repoChart string, version string, justTemplate bool, force bool, values map[string]interface{}) (*release.Release, error) {
	r.mx.Lock()
	defer r.mx.Unlock()

	// if repo chart is not passed, let's try to restore it from secret
	if repoChart == "" {
		var err error
		repoChart, err = r.restoreChart()
		if err != nil {
			return nil, errorx.Decorate(err, "failed to revive chart for release")
		}
	}

	ns := r.helmStorageNamespace()
	if ns == "" {
		ns = r.Settings.Namespace()
	}

	hc, err := r.HelmConfig(ns)
	if err != nil {
		return nil, errorx.Decorate(err, "failed to get helm config for namespace '%s'", ns)
	}

	cmd := action.NewUpgrade(hc)
	cmd.MaxHistory = r.Settings.MaxHistory

	cmd.Namespace = r.Settings.Namespace()
	cmd.Version = version
	cmd.Timeout = operationTimeout

	cmd.DryRun = justTemplate
	if cmd.DryRun {
		cmd.DryRunOption = "server"
	}
	cmd.ResetValues = true
	cmd.Force = force

	chrt, err := locateChart(cmd.ChartPathOptions, repoChart, r.Settings)
	if err != nil {
		return nil, err
	}

	res, err := cmd.Run(r.Orig.Name, chrt, values)
	if err != nil {
		return nil, err
	}

	if !justTemplate {
		log.Infof("Upgraded release: %s/%s#%d", res.Namespace, res.Name, res.Version)
	}

	return res, nil
}

func (r *Release) restoreChart() (string, error) {
	if r.restoredChartPath != "" {
		return r.restoredChartPath, nil
	}

	if r.Orig == nil || r.Orig.Chart == nil {
		return "", errors.New("release has no chart data to restore")
	}
	if r.Orig.Chart.Metadata == nil {
		return "", errors.New("release chart metadata is missing")
	}

	// we're unlikely to have the original chart, let's try the cheesy thing...

	log.Infof("Attempting to restore the chart for %s", r.Orig.Name)
	dir, err := os.MkdirTemp("", "khd-*")
	if err != nil {
		return "", errorx.Decorate(err, "failed to get temporary directory")
	}

	//restore Chart.yaml
	cdata, err := yaml.Marshal(r.Orig.Chart.Metadata)
	if err != nil {
		return "", errorx.Decorate(err, "failed to restore Chart.yaml")
	}
	err = os.WriteFile(path.Join(dir, "Chart.yaml"), cdata, 0644)
	if err != nil {
		return "", errorx.Decorate(err, "failed to write file Chart.yaml")
	}

	//restore known values
	vdata, err := yaml.Marshal(r.Orig.Chart.Values)
	if err != nil {
		return "", errorx.Decorate(err, "failed to restore values.yaml")
	}
	err = os.WriteFile(path.Join(dir, "values.yaml"), vdata, 0644)
	if err != nil {
		return "", errorx.Decorate(err, "failed to write file values.yaml")
	}

	// if possible, overwrite files with better alternatives
	// the release does not keep Raw, so Files has to bring back what templates read with .Files
	for _, f := range slices.Concat(r.Orig.Chart.Raw, r.Orig.Chart.Templates, r.Orig.Chart.Files) {
		// v1 charts: Chart.yaml already lists the enabled dependencies, these files list the disabled ones too
		if f.Name == "requirements.yaml" || f.Name == "requirements.lock" {
			continue
		}

		fname := path.Join(dir, f.Name)
		log.Debugf("Restoring file: %s", fname)
		err := os.MkdirAll(path.Dir(fname), 0755)
		if err != nil {
			return "", errorx.Decorate(err, "failed to create directory for file: %s", fname)
		}

		err = os.WriteFile(fname, f.Data, 0644)
		if err != nil {
			return "", errorx.Decorate(err, "failed to write file to restore chart: %s", fname)
		}
	}

	r.restoredChartPath = dir

	return dir, nil
}

func checkIfInstallable(ch *chart.Chart) error {
	switch ch.Metadata.Type {
	case "", "application":
		return nil
	}
	return errors.Errorf("%s charts are not installable", ch.Metadata.Type)
}

func NewRelease(hc HelmNSConfigGetter, orig *release.Release, settings *cli.EnvSettings, storageNamespace string) *Release {
	if storageNamespace == "" && orig != nil {
		storageNamespace = orig.Namespace
	}
	return &Release{
		HelmConfig:       hc,
		Orig:             orig,
		Settings:         settings,
		StorageNamespace: storageNamespace,
	}
}
