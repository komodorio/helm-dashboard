package objects

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/cli"
)

func TestNewDataLayer(t *testing.T) {
	testCases := []struct {
		name          string
		namespaces    []string
		version       string
		helmConfig    HelmConfigGetter
		devel         bool
		errorExpected bool
	}{
		{
			name:          "should return error when helm config is nil",
			namespaces:    []string{"namespace1", "namespace2"},
			version:       "1.0.0",
			helmConfig:    nil,
			devel:         false,
			errorExpected: true,
		},
		{
			name: "should return data layer when all parameters are correct",
			namespaces: []string{
				"namespace1",
				"namespace2",
			},
			version: "1.0.0",
			helmConfig: func(sett *cli.EnvSettings, ns string) (*action.Configuration, error) {
				return &action.Configuration{}, nil
			},
			devel:         false,
			errorExpected: false,
		},
	}
	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			dl, err := NewDataLayer(tt.namespaces, tt.version, tt.helmConfig, tt.devel)
			if tt.errorExpected {
				assert.Error(t, err, "Expected error but got nil")
			} else {
				assert.Nil(t, err, "NewDataLayer returned an error: %v", err)
				assert.NotNil(t, dl, "NewDataLayer returned nil")
				assert.Equal(t, tt.namespaces, dl.Namespaces, "NewDataLayer returned incorrect namespaces: %v", dl.Namespaces)
				assert.NotNil(t, dl.Cache, "NewDataLayer returned nil cache")
				assert.Equal(t, tt.version, dl.StatusInfo.CurVer, "NewDataLayer returned incorrect version: %v", dl.StatusInfo.CurVer)
				assert.False(t, dl.StatusInfo.Analytics, "NewDataLayer returned incorrect version: %v", dl.StatusInfo.CurVer)
				assert.NotNil(t, dl.appPerContext, "NewDataLayer returned nil appPerContext")
				assert.NotNil(t, dl.ConfGen, "NewDataLayer returned nil ConfGen")

			}
		})
	}
}

func TestParseManifestsCustomResourceSpec(t *testing.T) {
	const manifest = `apiVersion: v1
kind: ConfigMap
metadata:
  name: first
---
%s
---
apiVersion: v1
kind: Pod
metadata:
  name: last
spec:
  nodeSelector:
    disk: ssd
`

	testCases := []struct {
		name     string
		resource string
		kind     string
	}{
		{
			name: "string instead of a map",
			kind: "IPPool",
			resource: `apiVersion: projectcalico.org/v3
kind: IPPool
metadata:
  name: middle
  namespace: ns
spec:
  cidr: 10.0.0.0/16
  nodeSelector: all()`,
		},
		{
			name: "objects instead of strings in a map",
			kind: "CiliumBGPClusterConfig",
			resource: `apiVersion: cilium.io/v2
kind: CiliumBGPClusterConfig
metadata:
  name: middle
  namespace: ns
spec:
  nodeSelector:
    matchLabels:
      rack: rack0`,
		},
	}
	for _, tt := range testCases {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseManifests(fmt.Sprintf(manifest, tt.resource))
			require.NoError(t, err)
			require.Len(t, res, 3)

			assert.Equal(t, "first", res[0].Name)

			assert.Equal(t, tt.kind, res[1].Kind)
			assert.Equal(t, "middle", res[1].Name)
			assert.Equal(t, "ns", res[1].Namespace)
			assert.Empty(t, res[1].Spec)

			assert.Equal(t, "last", res[2].Name)
			assert.Equal(t, map[string]string{"disk": "ssd"}, res[2].Spec.NodeSelector)
		})
	}
}

func TestParseManifestsInvalid(t *testing.T) {
	for name, manifest := range map[string]string{
		"not a resource":             "just a text",
		"wrong type outside of spec": "kind: ConfigMap\nmetadata: text\n",
	} {
		t.Run(name, func(t *testing.T) {
			res, err := ParseManifests(manifest)
			assert.Error(t, err)
			assert.Empty(t, res)
		})
	}
}

func TestDecodeCarpKeepsStatusOfCustomResource(t *testing.T) {
	res, err := decodeCarp[extendedCarp]([]byte(`{
		"kind": "CiliumBGPClusterConfig",
		"metadata": {"name": "bgp"},
		"spec": {"nodeSelector": {"matchLabels": {"rack": "rack0"}}},
		"status": {"conditions": [{"type": "Ready", "status": "False", "reason": "NoPeers"}]}
	}`))
	require.NoError(t, err)
	assert.Equal(t, "bgp", res.Name)
	require.Len(t, res.Status.Conditions, 1)
	assert.Equal(t, "NoPeers", res.Status.Conditions[0].Reason)
}
