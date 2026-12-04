package mermaid

import (
	"context"

	"github.com/charmbracelet/x/ansi"
)

// Renderer is the asynchronous draw and nonblocking cache used by the views.
type Renderer interface {
	Render(context.Context, string, int, ansi.Method) Result
	Lookup(string, int, ansi.Method) (Result, bool)
}

type naturalRenderer interface {
	RenderNatural(context.Context, string, ansi.Method) Result
	LookupNatural(string, ansi.Method) (Result, bool)
}

// RenderViewport keeps an ordinary fit, including a successful TD retry.
// Only width and row overflow can ask for the authored natural layout.
func RenderViewport(ctx context.Context, renderer Renderer, source string, width int, method ansi.Method) Result {
	result := renderer.Render(ctx, source, width, method)
	if natural, ok := renderer.(naturalRenderer); ok && (result.Status == TooWide || result.Status == TooTall) {
		return natural.RenderNatural(ctx, source, method)
	}
	return result
}

func LookupViewport(renderer Renderer, source string, width int, method ansi.Method) (Result, bool) {
	result, found := renderer.Lookup(source, width, method)
	if natural, ok := renderer.(naturalRenderer); ok && found && (result.Status == TooWide || result.Status == TooTall) {
		return natural.LookupNatural(source, method)
	}
	return result, found
}
