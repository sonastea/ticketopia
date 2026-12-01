package persistence

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/sonastea/ticketopia/internal/history"
	"github.com/sonastea/ticketopia/internal/saved"
)

func decodeSavedUpdate(data []byte) *saved.Update {
	var update saved.Update
	if json.Unmarshal(data, &update) != nil {
		return nil
	}
	update.Changes = slices.DeleteFunc(update.Changes, func(change history.Change) bool {
		switch change.Kind {
		case "date", "venue", "cancellation", "postponement":
			return false
		default:
			return true
		}
	})
	if len(update.Changes) == 0 {
		return nil
	}
	return &update
}

func (r *SavedRepository) resolveSavedVenues(ctx context.Context, items []saved.Item) {
	var ids map[string]bool
	var updates []*saved.Update
	for _, item := range items {
		if item.Update == nil {
			continue
		}
		for _, change := range item.Update.Changes {
			if change.Kind != "venue" {
				continue
			}
			if ids == nil {
				ids = make(map[string]bool)
			}
			for _, side := range []json.RawMessage{change.Before, change.After} {
				var venues []string
				if json.Unmarshal(side, &venues) == nil {
					for _, id := range venues {
						ids[id] = true
					}
				}
			}
			updates = append(updates, item.Update)
		}
	}
	if len(ids) == 0 {
		return
	}
	args := make([]any, 0, len(ids))
	for id := range ids {
		args = append(args, id)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT venue_id,JSON_VALUE(snapshot,'$.name') FROM venues WHERE venue_id IN (`+placeholders(len(args))+`)`, args...)
	if err != nil {
		return // The notice can still report that the venue changed.
	}
	defer rows.Close()
	names := make(map[string]string, len(ids))
	for rows.Next() {
		var id string
		var name *string
		if rows.Scan(&id, &name) != nil {
			return
		}
		if name != nil {
			names[id] = *name
		}
	}
	if rows.Err() == nil {
		for _, update := range updates {
			update.VenueNames = names
		}
	}
}
