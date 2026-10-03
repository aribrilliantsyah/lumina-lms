// Package actor identifies who is making a request.
package actor

import "context"

// Actor is the authenticated user and their roles.
type Actor struct {
	User  string
	Roles []string
}

// Guest is the anonymous actor.
var Guest = Actor{User: "Guest", Roles: []string{"Guest"}}

// System is the Administrator, bypassing every permission.
var System = Actor{User: "Administrator", Roles: []string{"Administrator", "System Manager", "Moderator", "Course Creator", "Batch Evaluator", "All"}}

// IsAdmin reports whether the actor is the Administrator user.
func (a Actor) IsAdmin() bool { return a.User == "Administrator" }

// IsGuest reports whether the actor is anonymous.
func (a Actor) IsGuest() bool { return a.User == "" || a.User == "Guest" }

// HasRole reports whether the actor has role r (Administrator has all).
func (a Actor) HasRole(r string) bool {
	if a.IsAdmin() {
		return true
	}
	for _, x := range a.Roles {
		if x == r {
			return true
		}
	}
	return false
}

// HasAnyRole reports whether the actor has any of roles.
func (a Actor) HasAnyRole(roles ...string) bool {
	for _, r := range roles {
		if a.HasRole(r) {
			return true
		}
	}
	return false
}

// IsSystemManager reports Administrator or System Manager.
func (a Actor) IsSystemManager() bool { return a.IsAdmin() || a.HasRole("System Manager") }

type ctxKey struct{}

// With stores the actor in ctx.
func With(ctx context.Context, a Actor) context.Context { return context.WithValue(ctx, ctxKey{}, a) }

// From returns the actor in ctx, Guest when absent.
func From(ctx context.Context) Actor {
	if a, ok := ctx.Value(ctxKey{}).(Actor); ok {
		return a
	}
	return Guest
}
