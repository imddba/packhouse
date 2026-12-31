//go:build integration

package sqlstore_test

import (
	"testing"
	"time"

	"example.com/packhouse/internal/apperr"
	"example.com/packhouse/internal/model"
	"example.com/packhouse/internal/testkit"
)

func TestNamespaceLifecycle(t *testing.T) {
	t.Parallel()
	st, clk := newStore(t)
	ctx := t.Context()

	company, err := st.CreateNamespace(ctx, model.Namespace{
		Format: model.FormatMaven, Prefix: "com.company", OwnerGroup: "platform", Status: model.NamespacePending, RequestedBy: "alice",
	})
	testkit.NoErr(t, err, "create")
	if company.ID == 0 || company.Status != model.NamespacePending || company.RequestedBy != "alice" || company.ReviewedBy != "" || !company.CreatedAt.Equal(testkit.Epoch) {
		t.Fatalf("created: %+v", company)
	}
	_, err = st.CreateNamespace(ctx, model.Namespace{Format: model.FormatMaven, Prefix: "com.company", OwnerGroup: "other", Status: model.NamespacePending, RequestedBy: "bob"})
	wantCode(t, err, apperr.Conflict)
	_, err = st.CreateNamespace(ctx, model.Namespace{Format: model.FormatMaven, Prefix: "com.Company", OwnerGroup: "other", Status: model.NamespacePending, RequestedBy: "bob"})
	testkit.NoErr(t, err, "prefixes compare byte-wise")
	goNS, err := st.CreateNamespace(ctx, model.Namespace{
		Format: model.FormatGo, Prefix: "com.company", OwnerGroup: "platform", Status: model.NamespaceApproved, RequestedBy: "admin", ReviewedBy: "admin",
	})
	testkit.NoErr(t, err, "same prefix in another format")

	clk.Advance(time.Minute)
	approved, err := st.ApproveNamespace(ctx, company.ID, "admin", clk.Now())
	testkit.NoErr(t, err, "approve")
	if approved.Status != model.NamespaceApproved || approved.ReviewedBy != "admin" || !approved.UpdatedAt.Equal(clk.Now()) || !approved.CreatedAt.Equal(testkit.Epoch) {
		t.Fatalf("approved: %+v", approved)
	}
	_, err = st.ApproveNamespace(ctx, company.ID, "admin", clk.Now())
	wantCode(t, err, apperr.Conflict)
	_, err = st.ApproveNamespace(ctx, 999999, "admin", clk.Now())
	wantCode(t, err, apperr.NotFound)

	all, err := st.ListNamespaces(ctx, model.NamespaceFilter{})
	testkit.NoErr(t, err, "list")
	if len(all) != 3 || all[0].ID != goNS.ID || all[1].Prefix != "com.Company" || all[2].Prefix != "com.company" {
		t.Fatalf("list order: %+v", all)
	}
	pending, err := st.ListNamespaces(ctx, model.NamespaceFilter{Status: model.NamespacePending})
	testkit.NoErr(t, err, "list pending")
	if len(pending) != 1 || pending[0].Prefix != "com.Company" {
		t.Fatalf("pending: %+v", pending)
	}
	mavenApproved, err := st.ListNamespaces(ctx, model.NamespaceFilter{Status: model.NamespaceApproved, Format: model.FormatMaven})
	testkit.NoErr(t, err, "list approved maven")
	if len(mavenApproved) != 1 || mavenApproved[0].ID != company.ID {
		t.Fatalf("approved maven: %+v", mavenApproved)
	}

	wantCode(t, st.DeleteNamespace(ctx, company.ID, model.NamespacePending), apperr.Conflict)
	wantCode(t, st.DeleteNamespace(ctx, 999999, ""), apperr.NotFound)
	testkit.NoErr(t, st.DeleteNamespace(ctx, pending[0].ID, model.NamespacePending), "reject pending")
	testkit.NoErr(t, st.DeleteNamespace(ctx, company.ID, ""), "delete approved")
	_, err = st.GetNamespace(ctx, company.ID)
	wantCode(t, err, apperr.NotFound)
	left, err := st.ListNamespaces(ctx, model.NamespaceFilter{})
	testkit.NoErr(t, err, "list after delete")
	if len(left) != 1 || left[0].ID != goNS.ID {
		t.Fatalf("left: %+v", left)
	}
}
