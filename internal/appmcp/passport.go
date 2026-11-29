package appmcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sonastea/ticketopia/internal/passport"
)

// Passport is the caller's private discovery passport and next discovery.
type Passport interface {
	Read(ctx context.Context, owner string) (passport.Passport, error)
	SetNext(ctx context.Context, owner, kind, id string) (passport.Passport, error)
	ClearNext(ctx context.Context, owner string) error
}

type nextDiscoveryInput struct {
	Kind string `json:"kind" jsonschema:"venue or genre"`
	ID   string `json:"id" jsonschema:"a venue ID (ticketmaster:...) or a genre's id (such as KnvZfZ7vAvE, never its name) from my_passport, its suggestions or an event's venues and classifications"`
}

type nextDiscoveryState struct {
	Cleared bool `json:"cleared"`
}

// addPassportTools registers the passport tools. They act only on the
// token's account and never publish: the passport is private.
func addPassportTools(server *mcp.Server, d Deps) {
	if d.Passport == nil {
		return
	}
	addTool(server, d, &mcp.Tool{Name: "my_passport", Title: "My discovery passport", OutputSchema: outputSchema[passport.Passport](),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no},
		Description: "The signed-in user's private discovery passport: each distinct venue and genre they explored through their own saves, " +
			"Interested choices (with self-reported Going and Went), recommendations and follows, at level discovered, saved (an event there is saved) " +
			"or attended (they marked an event there Went; self-reported, not verified). A followed artist adds the genre most of their stored listings are in. " +
			"Counts are the person's current actions, so removing their last one at a venue or genre removes it; browsing never adds anything. " +
			"next is their optional chosen next discovery with up to 5 upcoming stored listings, each run of dates shown once (at the venue, or in the genre around their saved city); " +
			"next.level is not_yet when it isn't in the passport yet, and for a genre needs_location: true means they have no saved city, so upcoming is empty: ask them to set one in their preferences. " +
			"while no next discovery is chosen, suggestions are venues and genres around their saved city that aren't in the passport yet, where upcoming counts every listed date, runs included. Nothing here is public."},
		privateTool(d, func(ctx context.Context, owner string, _ struct{}) (passport.Passport, error) {
			return d.Passport.Read(ctx, owner)
		}))
	addTool(server, d, &mcp.Tool{Name: "set_next_discovery", Title: "Set next discovery", OutputSchema: outputSchema[passport.Passport](),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
		Description: "Choose the one venue or genre the signed-in user wants to aim for next in their private passport, replacing any earlier choice. " +
			"It needs a stored listing there; use an ID from my_passport (entries or suggestions) or an event. Ask the person before replacing a choice they made. " +
			"Returns the updated passport. The choice is private and never expires."},
		privateTool(d, func(ctx context.Context, owner string, in nextDiscoveryInput) (passport.Passport, error) {
			return d.Passport.SetNext(ctx, owner, in.Kind, in.ID)
		}))
	addTool(server, d, &mcp.Tool{Name: "clear_next_discovery", Title: "Clear next discovery", OutputSchema: outputSchema[nextDiscoveryState](),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
		Description: "Remove the signed-in user's next discovery. Their passport entries are unchanged. Clearing when none is set changes nothing."},
		privateTool(d, func(ctx context.Context, owner string, _ struct{}) (nextDiscoveryState, error) {
			return nextDiscoveryState{Cleared: true}, d.Passport.ClearNext(ctx, owner)
		}))
}
