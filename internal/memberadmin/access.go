package memberadmin

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Access is whether Cloudflare Access admits a member of a gated instance:
// whether its login email was in the set the instance's recipe last applied.
type Access string

const (
	// AccessGranted: the last recorded apply included the member's email.
	AccessGranted Access = "granted"
	// AccessPendingGrant: it did not (or nothing was applied yet); the
	// recipe must run before Access lets the member in.
	AccessPendingGrant Access = "pending_grant"
	// AccessInactive: the member is inactive, so Access is not to admit
	// them; an applied email of theirs is a pending revocation.
	AccessInactive Access = "inactive"
)

// AccessMember is a member as Access sees it: the lower-case login email
// and whether the member is active (only active members are admitted).
type AccessMember struct {
	Email  string
	Active bool
}

// AccessRecipes maps each instance whose Cloudflare Access email list is
// applied by hand to the recipe that applies it (--maurice-access-recipes),
// e.g. maurice-crapettes → "just cloudflared". An instance it does not list
// is not gated: it reports no access and nothing pending.
type AccessRecipes map[string]string

// Recipe returns instance's recipe and whether instance is gated.
func (r AccessRecipes) Recipe(instance string) (string, bool) {
	recipe, ok := r[instance]
	return recipe, ok
}

// ParseAccessRecipes reads a comma-separated list of instance=recipe pairs,
// blank items skipped. It refuses an item without "=", an empty instance or
// recipe and an instance listed twice.
func ParseAccessRecipes(list string) (AccessRecipes, error) {
	recipes := AccessRecipes{}
	for item := range strings.SplitSeq(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		instance, recipe, ok := strings.Cut(item, "=")
		instance, recipe = strings.TrimSpace(instance), strings.TrimSpace(recipe)
		if !ok || instance == "" || recipe == "" {
			return nil, fmt.Errorf("%q is not instance=recipe", item)
		}
		if _, dup := recipes[instance]; dup {
			return nil, fmt.Errorf("instance %s is listed twice", instance)
		}
		recipes[instance] = recipe
	}
	return recipes, nil
}

// Grants is the set of emails Cloudflare Access was last applied with on
// an instance (app_member_access_grants), lower-cased and sorted.
type Grants struct {
	Emails []string
	// AppliedAt is the last recorded apply; nil before the first.
	AppliedAt *time.Time
}

// Has reports whether the last apply included the lower-case email.
func (g Grants) Has(email string) bool {
	_, found := slices.BinarySearch(g.Emails, email)
	return found
}

// AccessStep is what the owner must run so Cloudflare Access admits exactly
// an instance's active members: the recipe, why, and the emails it will grant and
// revoke (each sorted).
type AccessStep struct {
	Recipe string
	Reason string
	Grant  []string
	Revoke []string
}

// AccessReport is a gated instance's access state: each member's access,
// the applied emails that are no active member's, and the step to run when
// the two sets differ.
type AccessReport struct {
	// Recipe is the instance's recipe; empty when it is not gated, and
	// then everything else is empty.
	Recipe string
	// Members maps each member's lower-case login email to its access.
	Members map[string]Access
	// PendingRevocations lists the applied emails with no member row or
	// of an inactive member, sorted.
	PendingRevocations []string
	// Steps holds the one step to run, or none when in sync.
	Steps []AccessStep
}

// Access returns the member's access and whether the instance is gated.
func (r AccessReport) Access(email string) (Access, bool) {
	access, ok := r.Members[email]
	return access, ok
}

// Pending reports whether the lower-case email is a member Access does not
// admit yet on a gated instance.
func (r AccessReport) Pending(email string) bool {
	access, ok := r.Members[email]
	return ok && access == AccessPendingGrant
}

// BuildAccessReport compares the active members with grants on an instance
// gated by recipe (an inactive member is AccessInactive); an empty recipe
// gives the empty report.
func BuildAccessReport(recipe string, members []AccessMember, grants Grants) AccessReport {
	if recipe == "" {
		return AccessReport{}
	}
	report := AccessReport{Recipe: recipe, Members: make(map[string]Access, len(members))}
	var grant []string
	for _, member := range members {
		switch {
		case !member.Active:
			report.Members[member.Email] = AccessInactive
		case grants.Has(member.Email):
			report.Members[member.Email] = AccessGranted
		default:
			report.Members[member.Email] = AccessPendingGrant
			grant = append(grant, member.Email)
		}
	}
	for _, email := range grants.Emails {
		if access, member := report.Members[email]; !member || access == AccessInactive {
			report.PendingRevocations = append(report.PendingRevocations, email)
		}
	}
	slices.Sort(grant)
	if len(grant) > 0 || len(report.PendingRevocations) > 0 {
		report.Steps = []AccessStep{{
			Recipe: recipe,
			Reason: accessReason(grant, report.PendingRevocations, grants.AppliedAt),
			Grant:  grant,
			Revoke: report.PendingRevocations,
		}}
	}
	return report
}

// accessReason says why the recipe must run.
func accessReason(grant, revoke []string, appliedAt *time.Time) string {
	var parts []string
	if appliedAt == nil {
		parts = append(parts, "Cloudflare Access was never applied from the members")
	}
	if len(grant) > 0 {
		parts = append(parts, fmt.Sprintf("%d active member(s) not admitted yet: %s", len(grant), strings.Join(grant, ", ")))
	}
	if len(revoke) > 0 {
		parts = append(parts, fmt.Sprintf("%d removed or inactive member(s) still admitted: %s", len(revoke), strings.Join(revoke, ", ")))
	}
	return strings.Join(parts, "; ")
}

// normalizeAccessEmails validates emails as login emails (normalize) and
// returns them lower-cased, sorted, each once.
func normalizeAccessEmails(emails []string) ([]string, error) {
	out := make([]string, 0, len(emails))
	for i, email := range emails {
		entry, err := normalizeEmail(email)
		if err != nil {
			return nil, fmt.Errorf("emails[%d]: %w", i, err)
		}
		out = append(out, entry)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
