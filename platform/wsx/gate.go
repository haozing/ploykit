package wsx

import (
	"context"

	"github.com/haozing/ploykit/platform/webx"
)

func MemberGate(lookup func(ctx context.Context, workspaceID, userID string) (bool, error)) WorkspaceMember {
	return func(ctx context.Context, p *webx.Principal, workspaceID string) bool {
		if p == nil {
			return false
		}
		// A PAT's declared workspace scope bounds every room it may enter —
		// checked before the platform-admin shortcut, because a workspace-bound
		// PAT belonging to an admin must not escape its declared workspaces.
		// A nil or nil-list scope is unrestricted (AllowsWorkspace semantics).
		if !p.Scope.AllowsWorkspace(workspaceID) {
			return false
		}
		if p.IsPlatformAdmin {
			return true
		}
		if lookup == nil {
			return false
		}
		ok, err := lookup(ctx, workspaceID, p.UserID)
		if err != nil {
			return false
		}
		return ok
	}
}
