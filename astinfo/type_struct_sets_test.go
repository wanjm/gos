package astinfo

import "testing"

// TestSetsCommentSplit covers the sets annotation on an entity struct.
// It splits the comma-separated column list into structComment.Sets.
func TestSetsCommentSplit(t *testing.T) {
	var c structComment
	c.dealValuePair(setsKey, "id,owner_id")
	if len(c.Sets) != 2 || c.Sets[0] != "id" || c.Sets[1] != "owner_id" {
		t.Fatalf("Sets=%v, want [id owner_id]", c.Sets)
	}
}
