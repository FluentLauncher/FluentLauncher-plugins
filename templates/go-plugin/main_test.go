package main

import (
	"context"
	"testing"

	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

func TestExampleQueryAndView(t *testing.T) {
	h := newHandler()
	h.prefix = "[ok] "

	results, err := h.Query(context.Background(), pluginsdk.Query{Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Title != "[ok] hello" {
		t.Fatalf("unexpected results: %+v", results)
	}

	vm, err := h.OpenView(context.Background(), pluginsdk.ViewOpenRequest{SessionID: "s1", ViewID: "settings"})
	if err != nil {
		t.Fatal(err)
	}
	if vm.Layout != pluginsdk.ViewLayoutCard || len(vm.Blocks) == 0 {
		t.Fatalf("unexpected view model: %+v", vm)
	}

	res, err := h.HandleViewEvent(context.Background(), pluginsdk.ViewEvent{
		SessionID: "s1",
		ViewID:    "settings",
		Type:      pluginsdk.ViewEventChange,
		TargetID:  "prefix",
		Value:     "> ",
	})
	if err != nil || res.View == nil {
		t.Fatalf("HandleViewEvent failed: %v", err)
	}
	if h.prefix != "> " {
		t.Fatalf("prefix not updated: %q", h.prefix)
	}
}
