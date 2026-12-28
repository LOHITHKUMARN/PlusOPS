package rbac

// Role constants matching the PulseOps RBAC model.
const (
	RoleSuperAdmin = "super_admin"
	RoleOrgAdmin   = "org_admin"
	RoleEngineer   = "engineer"
	RoleDeveloper  = "developer"
	RoleViewer     = "viewer"
)

var roleHierarchy = map[string]int{
	RoleViewer:     1,
	RoleDeveloper:  2,
	RoleEngineer:   3,
	RoleOrgAdmin:   4,
	RoleSuperAdmin: 5,
}

// IsValidRole returns true if role is one of the supported PulseOps RBAC roles.
func IsValidRole(role string) bool {
	_, ok := roleHierarchy[role]
	return ok
}

// HasAtLeast returns true when userRole meets or exceeds requiredRole in the hierarchy.
func HasAtLeast(userRole, requiredRole string) bool {
	uRank, okU := roleHierarchy[userRole]
	rRank, okR := roleHierarchy[requiredRole]
	if !okU || !okR {
		return false
	}
	return uRank >= rRank
}
