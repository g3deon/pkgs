package permissions

// The caps are constants, not settings: every implementation (this one, and any other) must refuse
// the same documents, so a program cannot loosen one. vectors.json pins each of them at its edge.
const (
	// MaxGrants is how many grants a set document may hold, counted as written, repeats included.
	MaxGrants = 1024
	// MaxResources is how many resources one grant may list, as written in a grant and, after
	// merging repeated grants, distinct in a set.
	MaxResources = 1024
	// MaxDocumentBytes is the size of a set or catalog document.
	MaxDocumentBytes = 1 << 20
	// MaxCatalogPermissions is how many permissions a catalog may declare.
	MaxCatalogPermissions = 1024
	// MaxScopes is how many scopes one catalog permission may declare.
	MaxScopes = 32
	// MaxResourceBytes is the longest resource ID.
	MaxResourceBytes = 64
	// MaxDescriptionBytes is the longest description of a catalog entry.
	MaxDescriptionBytes = 256
	// MaxSegmentBytes is the longest service, domain, action or scope.
	MaxSegmentBytes = 31
	// MaxPermissionBytes is the longest valid permission: four segments of 31 bytes, a colon and two
	// dots. It is exactly that, so the length check never refuses a valid text.
	MaxPermissionBytes = 4*MaxSegmentBytes + 3

	// maxNameBytes is the longest catalog name, domain.action.
	maxNameBytes = 2*MaxSegmentBytes + 1
)
