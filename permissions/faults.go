package permissions

import "go.g3deon.com/pkgs/fault"

// Module 918. All six come from a caller's input or a program's wrong call, so all are the caller's
// to fix. A refusal by Allows is not a fault: Allows answers with a bool, and the HTTP edge turns a false into
// httpserver's ErrPermissionDenied.
//
// No pair holds a text that was refused or a resource ID: a permission text is named only once it
// parsed (it is then a catalog word, not personal data).
var (
	ErrInvalidPermission  = fault.Define(91801, fault.InvalidArgument, "Invalid permission")
	ErrInvalidGrant       = fault.Define(91802, fault.InvalidArgument, "Invalid grant")
	ErrInvalidSet         = fault.Define(91803, fault.InvalidArgument, "Invalid permission set")
	ErrInvalidRequirement = fault.Define(91804, fault.InvalidArgument, "Invalid permission requirement")
	ErrInvalidCatalog     = fault.Define(91805, fault.InvalidArgument, "Invalid permission catalog")
	ErrNotInCatalog       = fault.Define(91806, fault.InvalidArgument, "The permission is not in the catalog")
)

// The reasons are fixed texts, shared with the other implementations through vectors.json, so they
// are spelled once.
const (
	reasonEmpty            = "Empty"
	reasonTooLong          = "Too long"
	reasonInvalidCharacter = "Invalid character"
	reasonNoService        = "No service"
	reasonTooManyColons    = "Too many colons"
	reasonTooFewSegments   = "Too few segments"
	reasonTooManySegments  = "Too many segments"
	reasonEmptySegment     = "Empty segment"
	reasonSegmentTooLong   = "Segment too long"
	reasonSegmentStart     = "Segment must start with a letter"
	reasonReserved         = "Reserved word"

	reasonResourcesNotAllowed = "Resources not allowed"
	reasonNoResources         = "No resources"
	reasonTooManyResources    = "Too many resources"
	reasonInvalidResource     = "Invalid resource"
	reasonZeroGrant           = "Zero grant"
	reasonOwnCannotBeDenied   = "Own cannot be denied"

	reasonTooLarge      = "Too large"
	reasonMalformedJSON = "Malformed JSON"
	reasonTooManyGrants = "Too many grants"

	reasonResourceWithoutScope = "Resource without a scope"
	reasonResourceWithAll      = "Resource with scope all"
	reasonScopeNeedsResource   = "Scope needs a resource"

	reasonNoPermissions      = "No permissions"
	reasonTooManyPermissions = "Too many permissions"
	reasonNotDomainAction    = "Not domain.action"
	reasonRepeatedName       = "Repeated name"
	reasonRepeatedScope      = "Repeated scope"
	reasonControlCharacter   = "Control character"
	reasonTooManyScopes      = "Too many scopes"
	reasonZeroCatalog        = "Zero catalog"

	reasonOtherService      = "Other service"
	reasonUnknownPermission = "Unknown permission"
	reasonScopeNotAllowed   = "Scope not allowed"
	reasonScopeRequired     = "Scope required"
	reasonScopeNotAdmitted  = "Scope not admitted"
)
