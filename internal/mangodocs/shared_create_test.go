package mangodocs

import (
	"context"
	"encoding/json"
	"github.com/andrk774/cloudbox/internal/files"
	"testing"
)

func TestCreateInSharedFolderPostgres(t *testing.T) {
	f := newDocsSecurityFixture(t)
	folder, e := f.fs.Mkdir(context.Background(), f.owner, nil, "Shared documents")
	if e != nil {
		t.Fatal(e)
	}
	f.grant(folder.ID, f.editor, true)
	f.grant(folder.ID, f.viewer, false)
	w := f.call(f.editor, "POST", "/api/docs/create", map[string]string{"name": "Team document", "type": "docx", "parent_id": folder.ID})
	if w.Code != 201 {
		t.Fatal("shared create failed", w.Code, w.Body.String())
	}
	var node files.Node
	if e = json.Unmarshal(w.Body.Bytes(), &node); e != nil {
		t.Fatal(e)
	}
	actual, e := f.fs.Get(context.Background(), f.owner, node.ID)
	if e != nil || actual.ParentID == nil || *actual.ParentID != folder.ID {
		t.Fatal("wrong owner or parent", e)
	}
	denied := f.call(f.viewer, "POST", "/api/docs/create", map[string]string{"name": "Unauthorized", "type": "docx", "parent_id": folder.ID})
	if denied.Code != 403 {
		t.Fatal("reader created file", denied.Code)
	}
	duplicate := f.call(f.editor, "POST", "/api/docs/create", map[string]string{"name": "Team document", "type": "docx", "parent_id": folder.ID})
	if duplicate.Code != 409 {
		t.Fatal("duplicate shared create not rejected", duplicate.Code)
	}
}
