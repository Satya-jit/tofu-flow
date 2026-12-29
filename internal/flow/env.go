package flow

import (
	"path/filepath"
	"strings"
)

// envTokens are directory/var-file name tokens recognised as
// environment names, mapped to their canonical form.
var envTokens = map[string]string{
	"prod": "prod", "production": "prod",
	"staging": "staging", "stage": "staging",
	"dev": "dev", "development": "dev",
	"qa": "qa", "uat": "uat", "sandbox": "sandbox",
}

func envFromName(name string) string {
	tokens := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	for _, tok := range tokens {
		if env, ok := envTokens[tok]; ok {
			return env
		}
	}
	return ""
}

// inferEnv resolves the environment for risk assessment so a plain
// `tofuflow plan` is sufficient in the common layouts. Precedence:
// explicit --env, non-default workspace, var-file name, then the
// working directory path (leaf first, e.g. envs/prod or prod-gke).
// The source is reported so inference is never silent.
func inferEnv(explicit, workspace, dir string, varFiles []string) (env, source string) {
	if explicit != "" {
		return explicit, "--env"
	}
	if workspace != "" && workspace != "default" {
		return workspace, "workspace"
	}
	for _, vf := range varFiles {
		if env := envFromName(filepath.Base(vf)); env != "" {
			return env, "var-file name"
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	parts := strings.Split(filepath.ToSlash(abs), "/")
	for i := len(parts) - 1; i >= 0 && i >= len(parts)-3; i-- {
		if env := envFromName(parts[i]); env != "" {
			return env, "directory name"
		}
	}
	return "", ""
}

// validWorkspaceName mirrors the workspace naming rules enforced by
// OpenTofu/Terraform, so an invalid --workspace fails immediately
// with a clear message instead of a child-process error.
func validWorkspaceName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_'
		if !ok {
			return false
		}
	}
	return true
}
