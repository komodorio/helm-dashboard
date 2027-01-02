package utils

import (
	"net/http/httptest"
	"os"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGetQueryProps(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tests := []struct {
		name     string
		endpoint string
		wantErr  bool
	}{
		{
			name:     "Get query props - all set with revRequired true",
			wantErr:  false,
			endpoint: "/api/v1/namespaces/komodorio/charts?name=testing&namespace=testing&revision=1",
		},
		{
			name:     "Get query props - no namespace with revRequired true",
			wantErr:  false,
			endpoint: "/api/v1/namespaces/komodorio/charts?name=testing&revision=1",
		},
		{
			name:     "Get query props - no name with revRequired true",
			wantErr:  true,
			endpoint: "/api/v1/namespaces/komodorio/charts?namespace=testing&revision=1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("GET", tt.endpoint, nil)
			_, err := GetQueryProps(c)
			if (err != nil) != tt.wantErr {
				t.Errorf("GetQueryProps() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
		})
	}
}

func TestChartAndVersion(t *testing.T) {
	tests := []struct {
		name      string
		params    string
		wantChart string
		wantVer   string
		wantError bool
	}{
		{
			name:      "Chart and version - successfully parsing chart and version",
			params:    "chart-1.0.0",
			wantChart: "chart",
			wantVer:   "1.0.0",
			wantError: false,
		},
		{
			name:      "Chart and version - successfully parsing chart and version",
			params:    "chart-v1.0.0",
			wantChart: "chart",
			wantVer:   "v1.0.0",
			wantError: false,
		},
		{
			name:      "Chart and version - successfully parsing chart and version",
			params:    "chart-v1.0.0-alpha",
			wantChart: "chart",
			wantVer:   "v1.0.0-alpha",
			wantError: false,
		},
		{
			name:      "Chart and version - successfully parsing chart and version",
			params:    "chart-1.0.0-alpha",
			wantChart: "chart",
			wantVer:   "1.0.0-alpha",
			wantError: false,
		},
		{
			name:      "Chart and version - parsing chart without version",
			params:    "chart",
			wantError: true,
		},
		{
			name:      "Chart and version - hyphenated chart name with prerelease and build metadata",
			params:    "my-chart-1.2.3-alpha.1+build.123",
			wantChart: "my-chart",
			wantVer:   "1.2.3-alpha.1+build.123",
			wantError: false,
		},
		{
			name:      "Chart and version - build metadata containing hyphen",
			params:    "chart-1.0.0+build-1",
			wantChart: "chart",
			wantVer:   "1.0.0+build-1",
			wantError: false,
		},
		{
			name:      "Chart and version - chart name containing semver-like segment",
			params:    "my-v1.0.0-app-2.0.0",
			wantChart: "my-v1.0.0-app",
			wantVer:   "2.0.0",
			wantError: false,
		},
		{
			name:      "Chart and version - chart name containing semver-like segment with prerelease",
			params:    "my-v1.0.0-app-2.0.0-rc.1",
			wantChart: "my-v1.0.0-app",
			wantVer:   "2.0.0-rc.1",
			wantError: false,
		},
		{
			name:      "Chart and version - non-semver multi-hyphen input returns error",
			params:    "my-app-1.0",
			wantError: true,
		},
		{
			name:      "Chart and version - version without chart name does not panic",
			params:    "1.0.0-alpha-1",
			wantError: true,
		},
		{
			name:      "Chart and version - leading hyphen with prerelease returns error",
			params:    "-1.0.0-alpha",
			wantError: true,
		},
		{
			name:      "Chart and version - empty chart name returns error",
			params:    "-1.0.0",
			wantError: true,
		},
		{
			name:      "Chart and version - empty version returns error",
			params:    "chart-",
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b, err := ChartAndVersion(tt.params)
			if (err != nil) != tt.wantError {
				t.Errorf("ChartAndVersion() error = %v, wantErr %v", err, tt.wantError)
				return
			}

			if a != tt.wantChart {
				t.Errorf("ChartAndVersion() got = %v, want %v", a, tt.wantChart)
			}

			if b != tt.wantVer {
				t.Errorf("ChartAndVersion() got1 = %v, want %v", b, tt.wantVer)
			}
		})
	}
}

func TestQualifiedKind(t *testing.T) {
	tests := []struct {
		kind       string
		apiVersion string
		want       string
	}{
		{"Widget", "new.example.com/v1alpha1", "Widget.new.example.com"},
		{"Widget", "old.example.com/v1alpha1", "Widget.old.example.com"},
		{"Deployment", "apps/v1", "Deployment"},
		{"ConfigMap", "v1", "ConfigMap"},
		{"ConfigMap", "", "ConfigMap"},
		{"Middleware", "traefik.io/v1alpha1", "Middleware.traefik.io"},
		{"Middleware", "traefik.containo.us/v1alpha1", "Middleware.traefik.containo.us"},
	}
	for _, tt := range tests {
		t.Run(tt.kind+"/"+tt.apiVersion, func(t *testing.T) {
			got := QualifiedKind(tt.kind, tt.apiVersion)
			if got != tt.want {
				t.Errorf("QualifiedKind(%q, %q) = %q, want %q", tt.kind, tt.apiVersion, got, tt.want)
			}
		})
	}
}

func TestEnvAsBool(t *testing.T) {
	// value: "true" | "1", default: false -> expect true
	t.Setenv("TEST", "true")
	want := true
	if EnvAsBool("TEST", false) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}
	t.Setenv("TEST", "1")
	want = true
	if EnvAsBool("TEST", false) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}

	// value: "false" | "0", default: true  -> expect false
	t.Setenv("TEST", "false")
	want = false
	if EnvAsBool("TEST", true) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}
	t.Setenv("TEST", "0")
	want = false
	if EnvAsBool("TEST", true) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}

	// value: "" | *, default: false -> expect false
	t.Setenv("TEST", "")
	want = false
	if EnvAsBool("TEST", false) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}
	t.Setenv("TEST", "10random")
	want = false
	if EnvAsBool("TEST", false) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}

	// value: "" | *, default: true -> expect true
	t.Setenv("TEST", "")
	want = true
	if EnvAsBool("TEST", true) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}
	t.Setenv("TEST", "10random")
	want = true
	if EnvAsBool("TEST", true) != want {
		t.Errorf("Env 'TEST' value '%v' should be parsed to %v", os.Getenv("TEST"), want)
	}
}
