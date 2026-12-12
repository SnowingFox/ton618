package protocol

import "testing"

func TestMachineCheckoutPathFor(t *testing.T) {
	for _, tc := range []struct {
		p    Project
		want string
	}{
		{Project{Name: "skills"}, "/workspace/skills"},
		{Project{Name: "Ton618"}, "/workspace/Ton618"},
		{Project{Name: "My App"}, "/workspace/my-app"},
		{Project{Name: "!!!", RepoURL: "https://github.com/o/repo-x.git"}, "/workspace/repo-x"},
		{Project{Name: "", RepoURL: "git@github.com:o/api.git"}, "/workspace/api"},
		{Project{ID: "p1"}, "/workspace/p1"},
		{Project{}, "/workspace/project"},
	} {
		if got := MachineCheckoutPathFor(tc.p); got != tc.want {
			t.Errorf("MachineCheckoutPathFor(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}
