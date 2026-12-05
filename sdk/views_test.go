package pluginsdk

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"slices"
	"testing"
)

type testViewHandler struct {
	closed []string
}

func (*testViewHandler) Query(context.Context, Query) ([]Result, error) { return nil, nil }
func (*testViewHandler) Execute(context.Context, ExecuteRequest) error  { return nil }
func (*testViewHandler) OpenView(_ context.Context, req ViewOpenRequest) (ViewModel, error) {
	return ViewModel{
		ViewID:     req.ViewID,
		Title:      "Test View",
		Layout:     ViewLayoutListDetail,
		Detachable: true,
	}, nil
}
func (*testViewHandler) HandleViewEvent(_ context.Context, ev ViewEvent) (ViewEventResult, error) {
	return ViewEventResult{
		View: &ViewModel{
			ViewID:     ev.ViewID,
			Title:      "Updated " + ev.Value,
			Layout:     ViewLayoutListDetail,
			StatusText: ev.TargetID,
		},
	}, nil
}
func (h *testViewHandler) CloseView(_ context.Context, req ViewCloseRequest) error {
	h.closed = append(h.closed, req.SessionID)
	return nil
}

func TestViewHandlerRPC(t *testing.T) {
	h := &testViewHandler{}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- ServeIO("vendor.views", h, inR, outW) }()

	send := func(msg string) map[string]any {
		t.Helper()
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(msg)))
		_, _ = inW.Write(hdr[:])
		_, _ = inW.Write([]byte(msg))
		if _, err := io.ReadFull(outR, hdr[:]); err != nil {
			t.Fatalf("read hdr: %v", err)
		}
		buf := make([]byte, binary.BigEndian.Uint32(hdr[:]))
		if _, err := io.ReadFull(outR, buf); err != nil {
			t.Fatalf("read body: %v", err)
		}
		var resp map[string]any
		if err := json.Unmarshal(buf, &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return resp
	}

	initResp := send(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	raw, _ := json.Marshal(initResp["result"])
	var initRes InitializeResult
	_ = json.Unmarshal(raw, &initRes)
	if !slices.Contains(initRes.Capabilities, "views.v1") {
		t.Fatalf("expected views.v1 capability, got %v", initRes.Capabilities)
	}

	openResp := send(`{"jsonrpc":"2.0","id":2,"method":"openView","params":{"sessionId":"s1","viewId":"dict"}}`)
	raw, _ = json.Marshal(openResp["result"])
	var vm ViewModel
	_ = json.Unmarshal(raw, &vm)
	if vm.Title != "Test View" || !vm.Detachable {
		t.Fatalf("unexpected openView result: %+v", vm)
	}

	evResp := send(`{"jsonrpc":"2.0","id":3,"method":"viewEvent","params":{"sessionId":"s1","viewId":"dict","type":"action","targetId":"play","value":"ok"}}`)
	raw, _ = json.Marshal(evResp["result"])
	var evRes ViewEventResult
	_ = json.Unmarshal(raw, &evRes)
	if evRes.View == nil || evRes.View.Title != "Updated ok" {
		t.Fatalf("unexpected viewEvent result: %+v", evRes)
	}

	_ = send(`{"jsonrpc":"2.0","id":4,"method":"closeView","params":{"sessionId":"s1"}}`)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeIO: %v", err)
	}
	if !slices.Equal(h.closed, []string{"s1"}) {
		t.Fatalf("expected s1 closed, got %v", h.closed)
	}
}
