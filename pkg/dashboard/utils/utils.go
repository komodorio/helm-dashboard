package utils

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

var FailLogLevel = log.WarnLevel // allows to suppress error logging in some situations

type ControlChan = chan struct{}

// semver2 regex with optional v prefix, anchored to match a full version string.
var semverRe = regexp.MustCompile(`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

func ChartAndVersion(x string) (string, string, error) {
	strs := strings.Split(x, "-")
	lens := len(strs)
	if lens < 2 {
		return "", "", errors.New("can't parse chart version string")
	}
	if lens == 2 {
		if strs[0] == "" || strs[1] == "" {
			return "", "", errors.New("can't parse chart version string")
		}
		return strs[0], strs[1], nil
	}
	for i := len(x) - 1; i > 0; i-- {
		if x[i] == '-' && semverRe.MatchString(x[i+1:]) {
			return x[:i], x[i+1:], nil
		}
	}
	return "", "", errors.New("can't parse chart version string")
}

func TempFile(txt string) (string, func(), error) {
	file, err := os.CreateTemp("", "helm_dashboard_*.yaml")
	if err != nil {
		return "", nil, err
	}

	err = os.WriteFile(file.Name(), []byte(txt), 0600)
	if err != nil {
		return "", nil, err
	}

	return file.Name(), func() { _ = os.Remove(file.Name()) }, nil
}

type CmdError struct {
	Command   []string
	OrigError error
	StdErr    string
}

func (e CmdError) Error() string {
	//return fmt.Sprintf("failed to run command %s:\nError: %s\nSTDERR:%s", e.Command, e.OrigError, e.StdErr)
	return string(e.StdErr)
}

func RunCommand(cmd []string, env map[string]string) (string, error) {
	log.Debugf("Starting command: %s", cmd)
	prog := exec.Command(cmd[0], cmd[1:]...)
	prog.Env = os.Environ()

	for k, v := range env {
		prog.Env = append(prog.Env, k+"="+v)
	}

	var stdout bytes.Buffer
	prog.Stdout = &stdout

	var stderr bytes.Buffer
	prog.Stderr = &stderr

	if err := prog.Run(); err != nil {
		log.StandardLogger().Logf(FailLogLevel, "Failed command: %s", cmd)
		serr := stderr.Bytes()
		if serr != nil {
			log.StandardLogger().Logf(FailLogLevel, "STDERR:\n%s", serr)
		}
		if eerr, ok := err.(*exec.ExitError); ok {
			return "", CmdError{
				Command:   cmd,
				StdErr:    string(serr),
				OrigError: eerr,
			}
		}

		return "", CmdError{
			Command:   cmd,
			StdErr:    string(serr),
			OrigError: err,
		}
	}

	sout := stdout.Bytes()
	serr := stderr.Bytes()
	log.Debugf("Command STDOUT:\n%s", sout)
	log.Debugf("Command STDERR:\n%s", serr)
	return string(sout), nil
}

type QueryProps struct {
	Namespace  string
	Name       string
	APIVersion string
}

func GetQueryProps(c *gin.Context) (*QueryProps, error) {
	qp := QueryProps{}

	qp.Namespace = c.Query("namespace")
	qp.Name = c.Query("name")
	qp.APIVersion = c.Query("apiVersion")
	if qp.Name == "" {
		return nil, errors.New("missing required query string parameter: name")
	}

	return &qp, nil
}

// QualifiedKind returns a group-qualified kind (e.g. "Widget.new.example.com")
// when apiVersion contains a group, allowing kubectl to disambiguate CRDs
// that share the same kind across different API groups.
func QualifiedKind(kind string, apiVersion string) string {
	if apiVersion == "" {
		return kind
	}
	group := apiVersion
	if idx := strings.Index(apiVersion, "/"); idx >= 0 {
		group = apiVersion[:idx]
	}
	// Core API group (e.g. "v1") has no group prefix
	if !strings.Contains(group, ".") {
		return kind
	}
	return kind + "." + group
}

func EnvAsBool(envKey string, envDef bool) bool {
	validSettableValues := []string{"false", "true", "0", "1"}
	envValue := os.Getenv(envKey)
	if slices.Contains(validSettableValues, envValue) {
		return envValue == "true" || envValue == "1"
	} else {
		return envDef
	}
}
