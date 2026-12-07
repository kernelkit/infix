// SPDX-License-Identifier: MIT

package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"infix/webui/internal/testutil"
)

func usersNACM() map[string]any {
	return map[string]any{"ietf-netconf-acm:nacm": map[string]any{
		"groups": map[string]any{"group": []any{
			map[string]any{"name": "admin", "user-name": []any{"admin"}},
			map[string]any{"name": "operator", "user-name": []any{"oper"}},
			map[string]any{"name": "guest", "user-name": []any{"walker"}},
			map[string]any{"name": "netops", "user-name": []any{"bob"}},
			map[string]any{"name": "locked", "user-name": []any{"dan"}},
		}},
		"rule-list": []any{
			map[string]any{"name": "admin-acl", "group": []any{"admin"}, "rule": []any{
				map[string]any{"name": "permit-all", "module-name": "*", "access-operations": "*", "action": "permit"},
			}},
			map[string]any{"name": "netops-acl", "group": []any{"netops"}, "rule": []any{
				map[string]any{"name": "ifaces", "module-name": "*", "access-operations": "*", "action": "permit",
					"path": "/ietf-interfaces:interfaces"},
				map[string]any{"name": "restart", "module-name": "*", "access-operations": "*", "action": "permit",
					"rpc-name": "system-restart"},
			}},
			map[string]any{"name": "locked-acl", "group": []any{"locked"}, "rule": []any{
				map[string]any{"name": "deny-all", "module-name": "*", "access-operations": "*", "action": "deny"},
				map[string]any{"name": "permit-all", "module-name": "*", "access-operations": "*", "action": "permit"},
			}},
		},
	}}
}

func usersHandler() (*ConfigureUsersHandler, *testutil.MockFetcher) {
	rc := testutil.NewMockFetcher()
	rc.SetResponse(candidatePath+"/ietf-netconf-acm:nacm", usersNACM())
	var users []any
	for _, name := range []string{"admin", "oper", "walker", "bob", "dan"} {
		users = append(users, map[string]any{"name": name})
	}
	rc.SetResponse(authPath, map[string]any{"ietf-system:system": map[string]any{
		"authentication": map[string]any{"user": users}}})
	return &ConfigureUsersHandler{RC: rc}, rc
}

func addMembers(h *ConfigureUsersHandler, group string, users ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/configure/users/groups/"+group+"/members",
		strings.NewReader(url.Values{"members": users}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("name", group)
	w := httptest.NewRecorder()
	h.AddGroupMembers(w, req)
	return w
}

func TestAddGroupMembersKeepsAnAdmin(t *testing.T) {
	h, _ := usersHandler()
	if w := addMembers(h, "operator", "admin"); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("moving the last admin: status %d", w.Code)
	}
	if w := addMembers(h, "operator", "walker"); w.Code != http.StatusNoContent {
		t.Errorf("moving a guest: status %d %s", w.Code, w.Body.String())
	}
	if w := addMembers(h, "admin", "walker"); w.Code != http.StatusNoContent {
		t.Errorf("adding an admin: status %d %s", w.Code, w.Body.String())
	}
}

func TestRemoveLastAdminIsRefused(t *testing.T) {
	h, _ := usersHandler()
	req := httptest.NewRequest(http.MethodDelete, "/configure/users/groups/admin/members/admin", nil)
	req.SetPathValue("name", "admin")
	req.SetPathValue("user", "admin")
	w := httptest.NewRecorder()
	h.RemoveGroupMember(w, req)
	if w.Code != http.StatusUnprocessableEntity {
		t.Errorf("status %d", w.Code)
	}
}

func TestDeleteUserLeavesItsGroup(t *testing.T) {
	h, rc := usersHandler()
	req := httptest.NewRequest(http.MethodDelete, "/configure/users/walker", nil)
	req.SetPathValue("name", "walker")
	h.DeleteUser(httptest.NewRecorder(), req)
	if len(rc.Patches) != 1 {
		t.Fatalf("patches %+v", rc.Patches)
	}
	var got []string
	for _, e := range rc.Patches[0].Edits {
		got = append(got, e.Op+" "+e.Target)
	}
	want := "remove /ietf-system:system/authentication/user=walker\n" +
		"remove /ietf-netconf-acm:nacm/groups/group=guest/user-name=walker"
	if strings.Join(got, "\n") != want {
		t.Errorf("edits\n%s", strings.Join(got, "\n"))
	}

	h, rc = usersHandler()
	req.SetPathValue("name", "admin")
	w := httptest.NewRecorder()
	h.DeleteUser(w, req)
	if w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
		t.Errorf("deleting the last admin: status %d, patches %d", w.Code, len(rc.Patches))
	}
}

func TestFullAccess(t *testing.T) {
	var raw nacmWrapper
	usersHandlerGet(t, &raw)
	for group, want := range map[string]bool{"admin": true, "netops": false, "locked": false, "guest": false} {
		if got := fullAccess(raw.NACM, group); got != want {
			t.Errorf("%s: full access %v", group, got)
		}
	}
}

func usersHandlerGet(t *testing.T, raw *nacmWrapper) {
	t.Helper()
	_, rc := usersHandler()
	if err := rc.Get(context.Background(), candidatePath+"/ietf-netconf-acm:nacm", raw); err != nil {
		t.Fatal(err)
	}
}

func TestStaleAdminNameDoesNotCount(t *testing.T) {
	h, rc := usersHandler()
	nacm := usersNACM()
	groups := nacm["ietf-netconf-acm:nacm"].(map[string]any)["groups"].(map[string]any)["group"].([]any)
	groups[0].(map[string]any)["user-name"] = []any{"admin", "gone"}
	rc.SetResponse(candidatePath+"/ietf-netconf-acm:nacm", nacm)
	req := httptest.NewRequest(http.MethodDelete, "/configure/users/admin", nil)
	req.SetPathValue("name", "admin")
	w := httptest.NewRecorder()
	h.DeleteUser(w, req)
	if w.Code != http.StatusUnprocessableEntity || len(rc.Patches) != 0 {
		t.Errorf("status %d, patches %d", w.Code, len(rc.Patches))
	}
}
