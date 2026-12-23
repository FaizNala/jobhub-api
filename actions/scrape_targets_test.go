package actions

import (
	"slices"
	"testing"
)

func TestExpandRoleQueriesSplitsListsAndDropsUmbrellas(t *testing.T) {
	got := expandRoleQueries("Software Engineer, Fullstack Developer, Backend Developer")
	want := []string{"software engineer", "fullstack developer", "backend developer"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}

	if empty := expandRoleQueries("Software & Technology"); len(empty) != 0 {
		t.Fatalf("expected umbrella label dropped, got %v", empty)
	}

	mixed := expandRoleQueries("IT & Software; Product Manager | product manager")
	if !slices.Equal(mixed, []string{"product manager"}) {
		t.Fatalf("expected deduplicated non-umbrella role, got %v", mixed)
	}
}
