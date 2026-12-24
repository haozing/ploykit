package wsx

import (
	"context"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
)

func TestMemberGatePATScope(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		p         *webx.Principal
		ws        string
		member    bool
		want      bool
		wantCalls int
	}{
		{
			name:      "workspace-scoped PAT allowed in declared workspace",
			p:         &webx.Principal{UserID: "u1", Source: webx.SourcePAT, Scope: &webx.CredentialScope{WorkspaceIDs: []string{"ws1"}}},
			ws:        "ws1",
			member:    true,
			want:      true,
			wantCalls: 1,
		},
		{
			name:      "workspace-scoped PAT denied outside declared workspace",
			p:         &webx.Principal{UserID: "u1", Source: webx.SourcePAT, Scope: &webx.CredentialScope{WorkspaceIDs: []string{"ws1"}}},
			ws:        "ws2",
			member:    true,
			want:      false,
			wantCalls: 0,
		},
		{
			name:      "empty workspace list denies all",
			p:         &webx.Principal{UserID: "u1", Source: webx.SourcePAT, Scope: &webx.CredentialScope{WorkspaceIDs: []string{}}},
			ws:        "ws1",
			member:    true,
			want:      false,
			wantCalls: 0,
		},
		{
			name:      "workspace-scoped admin PAT still bounded",
			p:         &webx.Principal{UserID: "root", Source: webx.SourcePAT, IsPlatformAdmin: true, Scope: &webx.CredentialScope{WorkspaceIDs: []string{"ws1"}}},
			ws:        "ws2",
			member:    true,
			want:      false,
			wantCalls: 0,
		},
		{
			name:      "unscoped admin PAT keeps admin shortcut",
			p:         &webx.Principal{UserID: "root", Source: webx.SourcePAT, IsPlatformAdmin: true},
			ws:        "ws2",
			want:      true,
			wantCalls: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls int
			gate := MemberGate(func(context.Context, string, string) (bool, error) {
				calls++
				return tc.member, nil
			})
			if got := gate(context.Background(), tc.p, tc.ws); got != tc.want {
				t.Fatalf("gate() = %v, want %v", got, tc.want)
			}
			if calls != tc.wantCalls {
				t.Fatalf("lookup calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}
