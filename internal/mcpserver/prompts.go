package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Prompt is a task the user can start from their agent, e.g. as a command.
type Prompt struct {
	Name, Title, Description, Text string
}

func (p Prompt) addTo(s *mcp.Server) {
	s.AddPrompt(&mcp.Prompt{Name: p.Name, Title: p.Title, Description: p.Description},
		func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{
				Description: p.Description,
				Messages:    []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: p.Text}}},
			}, nil
		})
}
