package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A forum topic a Memberships plan restricts is kept from non-members on the forum page and the
// forum REST API (topic, replies, topic list); an open topic and the administrator are unaffected.
func TestForumMembershipsRestrictedTopic(t *testing.T) {
	base, c, srv := gooSite(t)
	ctx := context.Background()
	forumActivateLink(t, c, base)
	cat, _ := srv.forumSaveForum(ctx, forumForumInput{Title: "General", Kind: "category"}, 1)
	fid, err := srv.forumSaveForum(ctx, forumForumInput{Title: "Lobby", ParentID: cat}, 1)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := srv.forumCreateTopic(ctx, forumNewTopic{ForumID: fid, AuthorID: 1, Title: "Members strategy", Content: "<p>VFMSECRETTOPIC members only</p>"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.forumCreateReply(ctx, forumNewReply{TopicID: secret.ID, AuthorID: 1, Content: "<p>VFMSECRETREPLY members only</p>"}); err != nil {
		t.Fatal(err)
	}
	open, err := srv.forumCreateTopic(ctx, forumNewTopic{ForumID: fid, AuthorID: 1, Title: "Open talk", Content: "<p>VFMOPENCONTENT for everyone</p>"})
	if err != nil {
		t.Fatal(err)
	}
	plan := &gooMembershipPlan{Name: "Inner circle", AccessMethod: "manual", AccessLength: "unlimited", Rules: gmemRules{ContentPostIDs: []int64{secret.ID}}}
	if err := srv.gmemSavePlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	if err := srv.gooSetExtension(ctx, gmemKey, true); err != nil {
		t.Fatal(err)
	}
	anon := func(path string) (int, string) {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	secretPath := forumLocalPath(srv.forumTopicURL(ctx, secret, 1))
	openPath := forumLocalPath(srv.forumTopicURL(ctx, open, 1))
	if _, b := anon(openPath); !strings.Contains(b, "VFMOPENCONTENT") {
		t.Fatal("control: the open topic is not readable")
	}
	if _, b, _ := get(t, c, base+secretPath); !strings.Contains(b, "VFMSECRETTOPIC") {
		t.Error("control: the administrator cannot read the restricted topic")
	}
	if _, b := anon(secretPath); strings.Contains(b, "VFMSECRET") {
		t.Error("restricted topic readable by a visitor on the forum page")
	}
	if code, b := anon("/wp-json/forum/v1/topics/" + itoa64(secret.ID)); code == http.StatusOK || strings.Contains(b, "VFMSECRET") {
		t.Errorf("restricted topic readable over REST: %d", code)
	}
	if code, b := anon("/wp-json/forum/v1/topics/" + itoa64(secret.ID) + "/replies"); code == http.StatusOK || strings.Contains(b, "VFMSECRET") {
		t.Errorf("restricted topic's replies readable over REST: %d", code)
	}
	if _, b := anon("/wp-json/forum/v1/forums/" + itoa64(fid) + "/topics"); strings.Contains(b, "VFMSECRET") || !strings.Contains(b, "VFMOPENCONTENT") {
		t.Errorf("topic list: restricted text listed or open topic missing: %s", b)
	}
}
