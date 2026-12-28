package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Registry is the list of tools, each with the access it needs.
type Registry struct {
	// Prompts are offered at every access level.
	Prompts []Prompt
	tools   []registered
}

type registered struct {
	name string
	need Access
	add  func(*mcp.Server)
}

// Tool describes a tool to agents.
type Tool struct {
	Name        string
	Title       string
	Description string
	Need        Access
}

// Image is a tool result shown to the agent as a picture.
type Image struct {
	Data []byte // JPEG
	// Text says what it is.
	Text string
}

// Add registers a tool. What handle returns is sent as JSON (or as a picture,
// for an Image); its error is shown to the agent as the tool's failure.
func Add[In any](r *Registry, t Tool, handle func(ctx context.Context, in In) (any, error)) {
	destructive := t.Need == AccessDelete
	closed := false
	def := &mcp.Tool{
		Name:        t.Name,
		Title:       t.Title,
		Description: t.Description,
		Annotations: &mcp.ToolAnnotations{
			Title:           t.Title,
			ReadOnlyHint:    t.Need == AccessRead,
			DestructiveHint: &destructive,
			OpenWorldHint:   &closed,
		},
	}
	r.tools = append(r.tools, registered{name: t.Name, need: t.Need, add: func(s *mcp.Server) {
		mcp.AddTool(s, def, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			out, err := handle(ctx, in)
			if err != nil {
				return nil, nil, err
			}
			if img, ok := out.(Image); ok {
				return &mcp.CallToolResult{Content: []mcp.Content{
					&mcp.TextContent{Text: img.Text},
					&mcp.ImageContent{Data: img.Data, MIMEType: "image/jpeg"},
				}}, nil, nil
			}
			return nil, out, nil
		})
	}})
}

// Names lists the tools level allows.
func (r *Registry) Names(level Access) []string {
	var out []string
	for _, t := range r.tools {
		if level.Allows(t.need) {
			out = append(out, t.name)
		}
	}
	return out
}

func (r *Registry) addTo(s *mcp.Server, level Access) {
	for _, p := range r.Prompts {
		p.addTo(s)
	}
	for _, t := range r.tools {
		if level.Allows(t.need) {
			t.add(s)
		}
	}
}
