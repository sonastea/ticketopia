package appmcp

import (
	"context"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sonastea/ticketopia/internal/moderation"
	"github.com/sonastea/ticketopia/internal/picks"
)

// Picks are the caller's pick swaps: one show sent to one friend with a
// sentence about why, as a private link.
type Picks interface {
	List(ctx context.Context, owner string, values url.Values) (picks.Page, error)
	Get(ctx context.Context, viewer, id string) (picks.Thread, error)
	Open(ctx context.Context, viewer, link string) (picks.Pick, error)
	Create(ctx context.Context, owner, eventID, reason, replyTo string) (picks.Created, error)
	React(ctx context.Context, viewer, id, link, reaction string) (picks.Pick, error)
	Withdraw(ctx context.Context, owner, id string) error
}

// PickReports privately reports a pick's reason to moderators, as
// POST /api/v1/picks/{pick_id}/reports does.
type PickReports interface {
	ReportPick(ctx context.Context, who, pick, link, reason, text string) (moderation.Report, bool, error)
}

type picksInput struct {
	Box    string  `json:"box,omitempty" jsonschema:"received (default) or sent"`
	Limit  *int    `json:"limit,omitempty" jsonschema:"results per page, 1 to 100, default 20"`
	Cursor *string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page"`
}

func (in picksInput) values() url.Values {
	v := url.Values{}
	if in.Box != "" {
		v.Set("box", in.Box)
	}
	if in.Limit != nil {
		v.Set("limit", strconv.Itoa(*in.Limit))
	}
	if in.Cursor != nil {
		v.Set("cursor", *in.Cursor)
	}
	return v
}

type pickIDInput struct {
	PickID string `json:"pick_id" jsonschema:"a pick ID from my_picks, pick_details or open_pick_link"`
}

type pickLinkInput struct {
	Link string `json:"link" jsonschema:"the pick link exactly as it was shared (https://.../p/...), or just its token"`
}

type sendPickInput struct {
	EventID string `json:"event_id" jsonschema:"event ID from find_events or event_details, for example ticketmaster:G5v..."`
	Reason  string `json:"reason" jsonschema:"one sentence, in the person's own words, about why their friend might like this show; plain text up to 280 characters"`
	ReplyTo string `json:"reply_to,omitempty" jsonschema:"to send a pick back instead of a new link: the ID of a pick sent to the person that has can_pick_back"`
}

type reactInput struct {
	PickID   string `json:"pick_id" jsonschema:"the pick's ID"`
	Reaction string `json:"reaction" jsonschema:"saved (also saves the show privately), not_for_me, or went (self-reported, once the show's day has started)"`
	Link     string `json:"link,omitempty" jsonschema:"the pick's link, needed only the first time: reacting to a link nobody has reacted to makes the person its recipient"`
}

type reportPickInput struct {
	PickID  string `json:"pick_id" jsonschema:"the pick's ID"`
	Reason  string `json:"reason" jsonschema:"spam, abuse, private_information or other"`
	Context string `json:"context,omitempty" jsonschema:"optional private note for moderators, plain text up to 2000 characters"`
	Link    string `json:"link,omitempty" jsonschema:"the pick's link, when the person hasn't reacted to it yet; reporting then makes them its recipient"`
}

type withdrawnState struct {
	PickID    string `json:"pick_id"`
	Withdrawn bool   `json:"withdrawn"`
}

type pickReportState struct {
	Created bool              `json:"created"`
	Report  moderation.Report `json:"report"`
}

const pickPrivacy = "Picks are private between the sender and one recipient; nothing is public, and there is no free-text reply. "

// addPickTools registers the pick swap tools, each acting only on the
// token's account. None publish.
func addPickTools(server *mcp.Server, d Deps) {
	if d.Picks == nil {
		return
	}
	addTool(server, d, &mcp.Tool{Name: "my_picks", Title: "My picks", OutputSchema: outputSchema[picks.Page](),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no},
		Description: pickPrivacy + "The signed-in user's received picks (box received, the default) or sent picks (box sent), newest first, as GET /api/v1/me/picks. " +
			"Each has the show, the reason (empty with withheld set when the sender withdrew it or a moderator hid it), who it's from (from) and to (to, once someone reacted), " +
			"its status (open, reacted, withdrawn, expired or hidden), reaction, and what the person can do (can_react, can_pick_back, can_withdraw, can_report). " +
			"For the next page, pass next_cursor as cursor with the same box and limit."},
		privateTool(d, func(ctx context.Context, owner string, in picksInput) (picks.Page, error) {
			return d.Picks.List(ctx, owner, in.values())
		}))
	addTool(server, d, &mcp.Tool{Name: "pick_details", Title: "Pick details", OutputSchema: outputSchema[picks.Thread](),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no},
		Description: "A pick the signed-in user sent or received, with every pick in its swap so far (picks back and forth), oldest first, as GET /api/v1/me/picks/{pick_id}."},
		privateTool(d, func(ctx context.Context, owner string, in pickIDInput) (picks.Thread, error) {
			return d.Picks.Get(ctx, owner, in.PickID)
		}))
	addTool(server, d, &mcp.Tool{Name: "open_pick_link", Title: "Open pick link", OutputSchema: outputSchema[picks.Pick](),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no},
		Description: "Open a pick link someone shared with the signed-in user, as GET /api/v1/pick-links/{token}. Opening changes nothing. " +
			"While nobody has reacted, any signed-in person with the link can see it (role viewer); after that only its sender and recipient can. " +
			"A closed link (withdrawn, expired after 30 days, or hidden) is an error saying so."},
		privateTool(d, func(ctx context.Context, owner string, in pickLinkInput) (picks.Pick, error) {
			return d.Picks.Open(ctx, owner, in.Link)
		}))
	addTool(server, d, &mcp.Tool{Name: "send_pick", Title: "Send a pick", OutputSchema: outputSchema[picks.Created](),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &no},
		Description: pickPrivacy + "Create a pick of one show for one friend, as POST /api/v1/me/picks. Use a reason the person gave you; don't invent one. " +
			"Without reply_to it returns link_url, a private link shown only this once: give it to the person to send to their friend however they like; " +
			"the first other signed-in person to react becomes its recipient, and it closes after 30 days. With reply_to it sends a pick back in that swap, with no link. " +
			"Limits: 10 picks a day, and 5 waiting for a reaction at once."},
		privateTool(d, func(ctx context.Context, owner string, in sendPickInput) (picks.Created, error) {
			return d.Picks.Create(ctx, owner, in.EventID, in.Reason, in.ReplyTo)
		}))
	addTool(server, d, &mcp.Tool{Name: "react_to_pick", Title: "React to a pick", OutputSchema: outputSchema[picks.Pick](),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
		Description: "Record the signed-in user's reaction to a pick sent to them, as PUT /api/v1/me/picks/{pick_id}/reaction: saved (also saves the show to their private saved events), " +
			"not_for_me, or went (self-reported, only once the show's day has started). The sender sees the reaction. Changing it replaces the earlier one. " +
			"Pass link the first time, for a link nobody has reacted to: that makes the person its recipient. Ask the person which reaction they want."},
		privateTool(d, func(ctx context.Context, owner string, in reactInput) (picks.Pick, error) {
			return d.Picks.React(ctx, owner, in.PickID, in.Link, in.Reaction)
		}))
	addTool(server, d, &mcp.Tool{Name: "withdraw_pick", Title: "Withdraw a pick", OutputSchema: outputSchema[withdrawnState](),
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no},
		Description: "Withdraw a pick the signed-in user sent, as DELETE /api/v1/me/picks/{pick_id}: its link stops working and its reason is no longer shown to its recipient. It can't be undone."},
		privateTool(d, func(ctx context.Context, owner string, in pickIDInput) (withdrawnState, error) {
			return withdrawnState{PickID: in.PickID, Withdrawn: true}, d.Picks.Withdraw(ctx, owner, in.PickID)
		}))
	if d.PickReports != nil {
		addTool(server, d, &mcp.Tool{Name: "report_pick", Title: "Report a pick privately", OutputSchema: outputSchema[pickReportState](),
			Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, IdempotentHint: true, OpenWorldHint: &no},
			Description: "Privately ask moderators to review a pick's reason that was sent to the signed-in user, as POST /api/v1/picks/{pick_id}/reports. " +
				"Only the person and moderators see the report; the sender never learns who reported. Reporting again returns the same report. Only report when the person asks to."},
			privateTool(d, func(ctx context.Context, owner string, in reportPickInput) (pickReportState, error) {
				r, created, err := d.PickReports.ReportPick(ctx, owner, in.PickID, in.Link, in.Reason, in.Context)
				return pickReportState{Created: created, Report: r}, err
			}))
	}
}
