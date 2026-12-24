package wswire

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

type Frame struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
	EventID string          `json:"event_id,omitempty"`
}

const (
	CtrlAuth       = "auth"
	CtrlSubscribe  = "subscribe"
	CtrlUnsub      = "unsubscribe"
	ConfirmPrefix  = "confirmed:"
	RejectedPrefix = "rejected:"
)

const (
	ScopeWorkspace = "workspace"
	ScopeUser      = "user"
)

const (
	CapBatch        = "batch"
	CapNotification = "notification"
	CapWorkspace    = "workspace"
)

var (
	reservedScopes       = map[string]struct{}{ScopeWorkspace: {}, ScopeUser: {}}
	reservedCapabilities = map[string]struct{}{CapBatch: {}, CapNotification: {}, CapWorkspace: {}}
)

var (
	registryMu             sync.RWMutex
	registeredScopes       = map[string]struct{}{}
	registeredCapabilities = map[string]struct{}{}
)

const nameMaxLen = 32

func validName(name string) bool {
	if len(name) == 0 || len(name) > nameMaxLen {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z':
		case (c >= '0' && c <= '9') || c == '_':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func RegisterScope(name string) error {
	if !validName(name) {
		return fmt.Errorf("wswire: invalid scope name %q: must start with a lowercase letter, contain only [a-z0-9_], max %d chars", name, nameMaxLen)
	}
	if _, ok := reservedScopes[name]; ok {
		return fmt.Errorf("wswire: scope %q is reserved by the framework", name)
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, ok := registeredScopes[name]; ok {
		return fmt.Errorf("wswire: scope %q already registered", name)
	}
	registeredScopes[name] = struct{}{}
	return nil
}

func RegisterCapability(name string) error {
	if !validName(name) {
		return fmt.Errorf("wswire: invalid capability name %q: must start with a lowercase letter, contain only [a-z0-9_], max %d chars", name, nameMaxLen)
	}
	if _, ok := reservedCapabilities[name]; ok {
		return fmt.Errorf("wswire: capability %q is reserved by the framework", name)
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, ok := registeredCapabilities[name]; ok {
		return fmt.Errorf("wswire: capability %q already registered", name)
	}
	registeredCapabilities[name] = struct{}{}
	return nil
}

func IsRegisteredScope(name string) bool {
	registryMu.RLock()
	defer registryMu.RUnlock()
	_, ok := registeredScopes[name]
	return ok
}

func Capabilities() []string {
	out := []string{CapBatch, CapNotification, CapWorkspace}
	registryMu.RLock()
	registered := make([]string, 0, len(registeredCapabilities))
	for c := range registeredCapabilities {
		registered = append(registered, c)
	}
	registryMu.RUnlock()
	sort.Strings(registered)
	return append(out, registered...)
}

const ConnectedFrameType = "connected"

// ControlFrame is the canonical decode target for inbound control frames
// (auth / subscribe / unsubscribe). Control fields are accepted from EITHER
// shape (F16): the flat form `{"type":"subscribe","scope":"task","id":"1"}`
// and the nested form `{"type":"subscribe","payload":{"scope":"task","id":"1"}}`
// — the JS WsClient's send() encodes the nested one. A top-level field that
// is present in the JSON — including an explicit empty string — wins over the
// payload copy; only an absent or null top-level field falls back to payload.
type ControlFrame struct {
	Type    string          `json:"type"`
	Token   string          `json:"token"`
	Scope   string          `json:"scope"`
	ID      string          `json:"id"`
	Payload json.RawMessage `json:"payload"`
}

// DecodeControl parses a control frame and normalizes the nested payload into
// the flat fields: a top-level Scope/ID/Token that is absent or null is read
// out of payload when it is a JSON object. Explicit top-level values win,
// including explicit empty strings.
func DecodeControl(raw []byte) (ControlFrame, bool) {
	var cf ControlFrame
	if json.Unmarshal(raw, &cf) != nil {
		return ControlFrame{}, false
	}
	if len(cf.Payload) == 0 || string(cf.Payload) == "null" {
		return cf, true
	}
	var top struct {
		Token *string `json:"token"`
		Scope *string `json:"scope"`
		ID    *string `json:"id"`
	}
	if json.Unmarshal(raw, &top) != nil {
		return cf, true
	}
	if top.Token != nil && top.Scope != nil && top.ID != nil {
		return cf, true
	}
	var nested struct {
		Token *string `json:"token"`
		Scope *string `json:"scope"`
		ID    *string `json:"id"`
	}
	if json.Unmarshal(cf.Payload, &nested) == nil {
		if top.Scope == nil && nested.Scope != nil {
			cf.Scope = *nested.Scope
		}
		if top.ID == nil && nested.ID != nil {
			cf.ID = *nested.ID
		}
		if top.Token == nil && nested.Token != nil {
			cf.Token = *nested.Token
		}
	}
	return cf, true
}

func ScopeKey(prefix, id string) string { return prefix + ":" + id }

// WSName converts a dotted event name to the legacy colon form ("a.b" becomes
// "a:b").
//
// Deprecated: WS frame types carry dot-form event names verbatim (see
// wsx.Hub.BroadcastEvent); WSName's colon form does not match server-emitted
// frames. Use the event name as-is.
func WSName(dotEvent string) string {
	for i := 0; i < len(dotEvent); i++ {
		if dotEvent[i] == '.' {
			return dotEvent[:i] + ":" + dotEvent[i+1:]
		}
	}
	return dotEvent
}
