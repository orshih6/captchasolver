// Package cdp is a minimal Chrome DevTools Protocol client: it attaches to one
// existing tab of a Chrome started with --remote-debugging-port and sends
// commands to it. It never creates or closes tabs: closing the last tab of the
// findjobs CDP Chrome quits the browser.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Target is one entry of /json.
type Target struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	URL   string `json:"url"`
	WS    string `json:"webSocketDebuggerUrl"`
}

// Targets lists the page targets of the browser on port.
func Targets(ctx context.Context, port int) ([]Target, error) {
	all, err := AllTargets(ctx, port)
	if err != nil {
		return nil, err
	}
	var pages []Target
	for _, t := range all {
		if t.Type == "page" {
			pages = append(pages, t)
		}
	}
	return pages, nil
}

// AllTargets lists every target (pages and out-of-process iframes).
func AllTargets(ctx context.Context, port int) ([]Target, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json", port), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("no Chrome on port %d (start it with findjobs/tools/cdp_chrome.sh): %w", port, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var all []Target
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	return all, nil
}

// FindTab returns the one page whose URL or title contains match (case
// ignored), or whose id starts with it.
func FindTab(ctx context.Context, port int, match string) (Target, error) {
	pages, err := Targets(ctx, port)
	if err != nil {
		return Target{}, err
	}
	m := strings.ToLower(match)
	var hits []Target
	for _, p := range pages {
		if strings.HasPrefix(p.ID, match) || strings.Contains(strings.ToLower(p.URL), m) || strings.Contains(strings.ToLower(p.Title), m) {
			hits = append(hits, p)
		}
	}
	switch len(hits) {
	case 0:
		return Target{}, fmt.Errorf("no tab matches %q", match)
	case 1:
		return hits[0], nil
	}
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "\n  %s  %s", h.ID[:8], h.URL)
	}
	return Target{}, fmt.Errorf("%d tabs match %q, be more specific (or pass an id):%s", len(hits), match, b.String())
}

// Conn is a session with one tab.
type Conn struct {
	ws      *websocket.Conn
	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan reply
	done    chan struct{}
	err     error
}

type reply struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Dial attaches to the tab.
func Dial(ctx context.Context, t Target) (*Conn, error) {
	ws, _, err := websocket.Dial(ctx, t.WS, nil)
	if err != nil {
		return nil, fmt.Errorf("attach to tab %s: %w", t.ID, err)
	}
	ws.SetReadLimit(64 << 20) // screenshots
	c := &Conn{ws: ws, pending: map[int64]chan reply{}, done: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *Conn) read() {
	defer close(c.done)
	for {
		_, b, err := c.ws.Read(context.Background())
		if err != nil {
			c.mu.Lock()
			c.err = err
			for id, ch := range c.pending {
				close(ch)
				delete(c.pending, id)
			}
			c.mu.Unlock()
			return
		}
		var msg struct {
			ID int64 `json:"id"`
			reply
		}
		if json.Unmarshal(b, &msg) != nil || msg.ID == 0 {
			continue // events are not used
		}
		c.mu.Lock()
		ch := c.pending[msg.ID]
		delete(c.pending, msg.ID)
		c.mu.Unlock()
		if ch != nil {
			ch <- msg.reply
		}
	}
}

// Call sends method with params and decodes the result into out (may be nil).
func (c *Conn) Call(ctx context.Context, method string, params any, out any) error {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return fmt.Errorf("tab connection closed: %w", c.err)
	}
	c.nextID++
	id := c.nextID
	ch := make(chan reply, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	if params == nil {
		params = map[string]any{}
	}
	b, _ := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err := c.ws.Write(ctx, websocket.MessageText, b); err != nil {
		return err
	}
	select {
	case r, ok := <-ch:
		if !ok {
			return errors.New("tab connection closed")
		}
		if r.Error != nil {
			return fmt.Errorf("%s: %s", method, r.Error.Message)
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// Eval runs a JavaScript expression in the page and decodes its value.
func (c *Conn) Eval(ctx context.Context, expr string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text      string `json:"text"`
			Exception struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	err := c.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression": expr, "returnByValue": true, "awaitPromise": true,
	}, &r)
	if err != nil {
		return err
	}
	if r.Exception != nil {
		return fmt.Errorf("page script: %s %s", r.Exception.Text, r.Exception.Exception.Description)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

// Close detaches (the tab stays open).
func (c *Conn) Close() error {
	err := c.ws.Close(websocket.StatusNormalClosure, "")
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
	}
	return err
}
