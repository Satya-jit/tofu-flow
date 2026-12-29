package flow

import "testing"

func TestInferEnv(t *testing.T) {
	cases := []struct {
		name                string
		explicit, workspace string
		dir                 string
		varFiles            []string
		wantEnv, wantSource string
	}{
		{"explicit wins", "prod", "staging", "/x/dev", []string{"qa.tfvars"}, "prod", "--env"},
		{"workspace", "", "prod", "/x/dev", nil, "prod", "workspace"},
		{"var file", "", "default", "/x/app", []string{"envs/prod.tfvars"}, "prod", "var-file name"},
		{"directory leaf", "", "default", "/infra/envs/prod", nil, "prod", "directory name"},
		{"directory parent", "", "default", "/infra/prod-gke/cluster", nil, "prod", "directory name"},
		{"staging canonical", "", "default", "/infra/stage", nil, "staging", "directory name"},
		{"none", "", "default", "/infra/app", nil, "", ""},
		{"delivery not prod", "", "default", "/infra/delivery", nil, "", ""},
	}
	for _, tc := range cases {
		env, source := inferEnv(tc.explicit, tc.workspace, tc.dir, tc.varFiles)
		if env != tc.wantEnv || source != tc.wantSource {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", tc.name, env, source, tc.wantEnv, tc.wantSource)
		}
	}
}
