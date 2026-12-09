// highlight is a generic, reusable card tool: it takes items the model
// already found this turn ({title, url, price?, image_url?}) and promotes
// them into a masonry grid of link-out cards instead of prose. It has no
// idea what a "product" is — shopping is its first real caller (via the
// Shopper focus mode, see agent/driver.go's FocusModeShopper), not the only
// reason it exists. No network calls of its own: every url/title/price must
// come from something the model actually read this turn (a web_search
// result or a web_read page), never recalled from training data — see
// tools/descriptions/highlight.yaml for the prompt-level instruction that
// enforces this, since the schema itself can't. See
// docs/plans/shopping-mode.md for the full design.
package tools

import (
	"encoding/json"
	"fmt"

	"polaris/llm"
)

// highlightMaxItems mirrors visualize's reject-don't-truncate pattern
// (tools/visualize.go) — five is the actual ask ("top 3 or 5"), not a soft
// target with headroom above it, so exceeding it is a tool error the model
// can correct (pick the strongest candidates), not a silent drop.
const highlightMaxItems = 5

var highlightDef = llm.ToolDef{
	Type: "function",
	Function: llm.ToolFunctionDef{
		Name: "highlight",
		// Description is populated at call time by Defs()/AllDefs() from
		// tools/descriptions/highlight.yaml — see tools/catalog.go.
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"items": map[string]interface{}{
					"type":     "array",
					"minItems": 1,
					"description": "1-5 items to render as cards. Every url/title/price must come from " +
						"something you actually read this turn — never recalled from memory.",
					"items": map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"image_index": map[string]interface{}{
								"type": "integer",
								"description": "Instead of typing out title/url/image_url: the number of an image_search " +
									"result (or books/movies/music recommendation) to build this card from. Anything else you set on the item overrides it.",
							},
							"title": map[string]interface{}{"type": "string"},
							"url":   map[string]interface{}{"type": "string"},
							"price": map[string]interface{}{
								"type":        "string",
								"description": "Optional free text, e.g. \"$129.99\" or \"~$40, limited stock\" — not a structured amount.",
							},
							"image_url": map[string]interface{}{"type": "string"},
							"why": map[string]interface{}{
								"type": "string",
								"description": "Optional: one short sentence on why this pick fits what was asked. " +
									"This is the only place your reasoning for a specific item should go — do not " +
									"also restate it in your text reply.",
							},
						},
						// title/url aren't schema-required: an item may instead carry an
						// image_index that supplies them (handler validates either way).
					},
				},
			},
			"required": []string{"items"},
		},
	},
}

func init() { Register("highlight", handleHighlight) }

func handleHighlight(argsJSON string, ctx *Context, callID string) string {
	var args struct {
		Items []struct {
			Title    string `json:"title"`
			URL      string `json:"url"`
			Price    string `json:"price"`
			ImageURL string `json:"image_url"`
			Why      string `json:"why"`
			// ImageIndex fills any of the above the model left empty from an
			// image_search candidate (issue #124) — the candidate list only
			// shows titles, so without this the model couldn't highlight a
			// search result without retyping a URL it never saw.
			ImageIndex int `json:"image_index"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return emitToolError(ctx, "highlight", nil, "error: "+err.Error(), callID)
	}

	ctx.Emit("tool_call", map[string]interface{}{"tool": "highlight", "args": map[string]interface{}{"count": len(args.Items)}, "call_id": callID})

	fail := func(msg string) string {
		result := "error: " + msg
		ctx.Emit("tool_result", map[string]interface{}{"tool": "highlight", "result": result, "call_id": callID})
		return result
	}

	if len(args.Items) == 0 {
		return fail("items is required and must have at least one entry.")
	}
	if len(args.Items) > highlightMaxItems {
		return fail(fmt.Sprintf("too many items (%d) — highlight supports at most %d. Pick the strongest "+
			"candidates and call again with fewer.", len(args.Items), highlightMaxItems))
	}

	for i := range args.Items {
		item := &args.Items[i]
		if item.ImageIndex > 0 {
			card, ok := ctx.ImageCandidate(item.ImageIndex)
			if !ok {
				return fail(fmt.Sprintf("image_index %d is out of range — only %d image(s) found by image_search this turn.",
					item.ImageIndex, len(ctx.ImageCandidatesSnapshot())))
			}
			if item.Title == "" {
				item.Title = card.Title
			}
			if item.URL == "" {
				item.URL = card.URL
			}
			if item.ImageURL == "" {
				item.ImageURL = card.FullImageURL
				if item.ImageURL == "" {
					item.ImageURL = card.ImageURL
				}
			}
		}
		if item.Title == "" || item.URL == "" {
			return fail("every item requires a title and url.")
		}
		if ctx.Blocklist.Blocked(item.URL) {
			return fail(fmt.Sprintf("%s is a blocked source and can't be highlighted.", item.URL))
		}
	}

	for _, item := range args.Items {
		ctx.AddCard(Card{Title: item.Title, Price: item.Price, ImageURL: item.ImageURL, URL: item.URL, Kind: "highlight", Why: item.Why})
	}

	result := fmt.Sprintf("%d item(s) are now rendered as cards, each with its own why field if you set one — "+
		"do not re-list, re-link, or re-explain individual items in your text reply. Keep your reply to a short "+
		"wrap-up (1-2 sentences) or a clarifying question, if needed.", len(args.Items))
	log.Info("highlight", "count", len(args.Items))
	ctx.Emit("tool_result", map[string]interface{}{
		"tool":    "highlight",
		"result":  result,
		"cards":   ctx.CardsSnapshot(),
		"call_id": callID,
	})
	return result
}
