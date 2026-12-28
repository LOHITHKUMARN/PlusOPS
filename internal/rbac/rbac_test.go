package rbac

import "testing"

func TestRBACHierarchy(t *testing.T) {
	if !IsValidRole(RoleEngineer) {
		t.Fatalf("expected %s to be valid", RoleEngineer)
	}
	if IsValidRole("root") {
		t.Fatalf("expected unknown role to be invalid")
	}

	if !HasAtLeast(RoleOrgAdmin, RoleEngineer) {
		t.Fatalf("expected org_admin >= engineer")
	}
	if HasAtLeast(RoleViewer, RoleDeveloper) {
		t.Fatalf("expected viewer < developer")
	}
}
