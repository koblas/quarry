package importer_test

import (
	"testing"
	"time"

	"github.com/koblas/quarry/internal/importer"
	v9 "github.com/koblas/quarry/internal/quicken/v9"
	"github.com/koblas/quarry/internal/quicken/v9/v9fixture"
	"github.com/koblas/quarry/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_import_sets_split_memo_when_present(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "1.00", PostedDate: &posted})
	b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "1.00", Note: "split memo"})

	fake, _ := importOK(t, b)

	require.Len(t, fake.Rows.Splits, 1)
	require.NotNil(t, fake.Rows.Splits[0].Memo)
	assert.Equal(t, "split memo", *fake.Rows.Splits[0].Memo)
}

// The transaction's own amount is valid in every case, so only the split is refused.
func Test_import_refuses_a_split_amount_quarry_cannot_read(t *testing.T) {
	t.Parallel()
	const prefix = `a split of a transaction on 2024-03-02 in "Visa Infinite" `
	cases := []struct {
		name   string
		amount string
		want   string
	}{
		{name: "more_than_2_decimal_places", amount: "12.345", want: prefix + "has an amount of 12.345, which has more than 2 decimal places"},
		{name: "too_large_for_quarry", amount: "10000000000000.5", want: prefix + "has an amount of 10000000000000.5, which is too large for quarry's amounts"},
		{name: "text_amount", amount: "not-a-number", want: prefix + "has an amount that is not a number"},
		{name: "no_amount", amount: "", want: prefix + "has no amount"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := v9fixture.NewBuilder()
			acctPK := newVisa(b)
			posted := time.Date(2024, 3, 2, 0, 0, 0, 0, time.UTC)
			txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "12.34", PostedDate: &posted})
			b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: c.amount})

			reason, _ := importRefused(t, b)

			assert.Equal(t, c.want, reason)
		})
	}
}

func Test_import_skips_a_split_with_no_parent_whatever_its_amount(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "12.34", PostedDate: &posted})
	keptPK := b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "12.34"})
	b.Entry(v9fixture.EntryRow{Amount: "12.34"})

	fake, _ := importOK(t, b)

	require.Len(t, fake.Rows.Splits, 1)
	assert.Equal(t, "split-"+itoa(keptPK), fake.Rows.Splits[0].ID)
}

func Test_import_refuses_a_split_with_a_blob_amount(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newVisa(b)
	posted := time.Date(2024, 3, 2, 0, 0, 0, 0, time.UTC)
	txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "12.34", PostedDate: &posted})
	entryPK := b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "0.00"})
	dataPath := snapshotPath(t, b)
	setColumnBlob(t, dataPath, "ZCASHFLOWTRANSACTIONENTRY", "ZAMOUNT", entryPK, []byte{0x01, 0x02})

	reason, _ := importRefusedFrom(t, dataPath)

	assert.Equal(t, `a split of a transaction on 2024-03-02 in "Visa Infinite" has an amount that is not a number`, reason)
}

// An entry whose parent is a SmartCashFlowTransaction is dropped
// silently, the same as one whose parent was deleted or excluded.
func Test_import_skips_an_entry_whose_parent_is_a_smart_transaction(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	smartPK := b.Transaction(v9fixture.TransactionRow{
		Entity: v9fixture.EntSmartCashFlowTransaction, Account: acctPK, Amount: "1.00", PostedDate: &posted,
	})
	b.Entry(v9fixture.EntryRow{Parent: smartPK, Amount: "1.00"})
	keptPK := transactionWithEntry(b, v9fixture.TransactionRow{Account: acctPK, Amount: "2.00", PostedDate: &posted})

	fake, _ := importOK(t, b)

	require.Len(t, fake.Rows.Splits, 1)
	assert.Equal(t, "txn-"+itoa(keptPK), fake.Rows.Splits[0].TransactionID)
}

func Test_import_skips_a_split_whose_parent_transaction_does_not_exist(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	keptPK := transactionWithEntry(b, v9fixture.TransactionRow{Account: acctPK, Amount: "2.00", PostedDate: &posted})
	b.Entry(v9fixture.EntryRow{Parent: 999, Amount: "12.34"})

	fake, _ := importOK(t, b)

	require.Len(t, fake.Rows.Splits, 1)
	assert.Equal(t, "txn-"+itoa(keptPK), fake.Rows.Splits[0].TransactionID)
}

func Test_import_nulls_a_splits_category_it_cannot_resolve(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		category func(b *v9fixture.Builder) int64
	}{
		{name: "when_the_category_is_deleted", category: func(b *v9fixture.Builder) int64 {
			return b.Category(v9fixture.TagRow{Name: "Old", Type: new(int64(1)), Deleted: true})
		}},
		{name: "when_the_category_does_not_exist", category: func(*v9fixture.Builder) int64 { return 999 }},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := v9fixture.NewBuilder()
			acctPK := newChequing(b)
			posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
			txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "1.00", PostedDate: &posted})
			b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "1.00", CategoryTag: c.category(b)})

			fake, _ := importOK(t, b)

			require.Len(t, fake.Rows.Splits, 1)
			assert.Nil(t, fake.Rows.Splits[0].CategoryID)
		})
	}
}

// A split_tags link to a deleted tag is dropped, not stored with a
// dangling tag_id.
func Test_import_drops_a_split_tag_link_when_the_tag_is_deleted(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	deletedTagPK := b.UserTag(v9fixture.TagRow{Name: "Old", Deleted: true})
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "1.00", PostedDate: &posted})
	entryPK := b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "1.00"})
	b.LinkUserTag(entryPK, deletedTagPK)

	fake, _ := importOK(t, b)

	assert.Empty(t, fake.Rows.SplitTags)
}

// A split_tags link whose split was itself skipped (its parent is a
// Smart transaction) is dropped, even though the tag itself exists.
func Test_import_drops_a_split_tag_link_when_its_split_was_skipped(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	tagPK := b.UserTag(v9fixture.TagRow{Name: "Reimbursable"})
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	smartPK := b.Transaction(v9fixture.TransactionRow{
		Entity: v9fixture.EntSmartCashFlowTransaction, Account: acctPK, Amount: "1.00", PostedDate: &posted,
	})
	entryPK := b.Entry(v9fixture.EntryRow{Parent: smartPK, Amount: "1.00"})
	b.LinkUserTag(entryPK, tagPK)

	fake, _ := importOK(t, b)

	assert.Empty(t, fake.Rows.SplitTags)
}

// A split at Z_PK 0 exists, so a NULL split end read as 0 would link to it.
func Test_import_drops_a_split_tag_link_with_no_split(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	tagPK := b.UserTag(v9fixture.TagRow{Name: "Reimbursable"})
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "1.00", PostedDate: &posted})
	entryPK := b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "1.00"})
	b.LinkUserTag(entryPK, tagPK)
	b.LinkUserTag(0, tagPK)
	dataPath := snapshotPath(t, b)
	execOn(t, dataPath, "INSERT INTO ZCASHFLOWTRANSACTIONENTRY (Z_PK, ZPARENT, ZAMOUNT, ZQUICKENID) VALUES (0, ?, 0, 0)", txnPK)

	fake, _ := importOKFrom(t, dataPath)

	assert.Equal(t, []store.SplitTag{{SplitID: "split-" + itoa(entryPK), TagID: "tag-" + itoa(tagPK)}}, fake.Rows.SplitTags)
}

// A tag at Z_PK 0 exists, so a NULL tag end read as 0 would link to it.
func Test_import_drops_a_split_tag_link_with_no_tag(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	acctPK := newChequing(b)
	tagPK := b.UserTag(v9fixture.TagRow{Name: "Reimbursable"})
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "1.00", PostedDate: &posted})
	entryPK := b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "1.00"})
	b.LinkUserTag(entryPK, tagPK)
	b.LinkUserTag(entryPK, 0)
	dataPath := snapshotPath(t, b)
	execOn(t, dataPath, "INSERT INTO ZTAG (Z_PK, Z_ENT, ZNAME) VALUES (0, ?, 'Zero')", v9fixture.EntUserTag)

	fake, _ := importOKFrom(t, dataPath)

	assert.Equal(t, []store.SplitTag{{SplitID: "split-" + itoa(entryPK), TagID: "tag-" + itoa(tagPK)}}, fake.Rows.SplitTags)
}

func Test_import_skips_a_split_tag_link_whose_split_has_no_parent_transaction(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	tagPK := b.UserTag(v9fixture.TagRow{Name: "Reimbursable"})
	entryPK := b.Entry(v9fixture.EntryRow{Amount: "1.00"})
	b.LinkUserTag(entryPK, tagPK)

	fake, _ := importOK(t, b)

	assert.Empty(t, fake.Rows.SplitTags)
}

// taggedSplit adds an account, a tag and a split linked to that tag on b, returning the link importing it must produce.
func taggedSplit(b *v9fixture.Builder) store.SplitTag {
	acctPK := newChequing(b)
	tagPK := b.UserTag(v9fixture.TagRow{Name: "Reimbursable"})
	posted := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	txnPK := b.Transaction(v9fixture.TransactionRow{Account: acctPK, Amount: "1.00", PostedDate: &posted})
	entryPK := b.Entry(v9fixture.EntryRow{Parent: txnPK, Amount: "1.00"})
	b.LinkUserTag(entryPK, tagPK)
	return store.SplitTag{SplitID: "split-" + itoa(entryPK), TagID: "tag-" + itoa(tagPK)}
}

func Test_import_reads_split_tags_from_the_renumbered_join_table(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder().WithInsertedEntity("AccountGroup", 2)
	want := taggedSplit(b)
	fake := &fakeStore{}

	_, err := importResolvingEntities(t, fake, snapshotPath(t, b))

	require.NoError(t, err)
	assert.Equal(t, []store.SplitTag{want}, fake.Rows.SplitTags)
}

func Test_import_cannot_read_the_renumbered_join_table_without_an_entity_resolver(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder().WithInsertedEntity("AccountGroup", 2)
	taggedSplit(b)

	_, err := importBuilt(t, &fakeStore{}, b)

	require.ErrorContains(t, err, "read split tags")
	require.ErrorContains(t, err, "no such table: Z_15USERTAGS")
}

func Test_import_reads_the_join_table_as_written_when_the_resolver_cannot_rename_one_of_its_names(t *testing.T) {
	t.Parallel()
	for _, unresolvable := range []string{"Z_15USERTAGS", "Z_15CASHFLOWTRANSACTIONENTRIES", "Z_76USERTAGS"} {
		t.Run(unresolvable, func(t *testing.T) {
			t.Parallel()
			b := v9fixture.NewBuilder()
			want := taggedSplit(b)
			resolve := func(name string, _ map[string][]int64) (string, bool) {
				return "NOT_A_NAME", name != unresolvable
			}
			fake := &fakeStore{}

			_, err := importer.NewServer(importer.WithStore(fake), importer.WithEntityResolver(resolve)).
				Import(t.Context(), store.SnapshotRef{Path: snapshotPath(t, b)})

			require.NoError(t, err)
			assert.Equal(t, []store.SplitTag{want}, fake.Rows.SplitTags)
		})
	}
}

func Test_import_reads_the_join_table_as_written_when_the_entity_resolver_is_nil(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	want := taggedSplit(b)
	fake := &fakeStore{}

	_, err := importer.NewServer(importer.WithStore(fake), importer.WithEntityResolver(nil)).
		Import(t.Context(), store.SnapshotRef{Path: snapshotPath(t, b)})

	require.NoError(t, err)
	assert.Equal(t, []store.SplitTag{want}, fake.Rows.SplitTags)
}

func Test_import_reads_split_tags_literally_when_cashflowtransactionentry_is_absent(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder().WithoutEntity("CashFlowTransactionEntry")
	want := taggedSplit(b)
	fake := &fakeStore{}

	_, err := importResolvingEntities(t, fake, snapshotPath(t, b))

	require.NoError(t, err)
	assert.Equal(t, []store.SplitTag{want}, fake.Rows.SplitTags)
}

func Test_import_refuses_when_cashflowtransactionentry_is_listed_twice(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder()
	taggedSplit(b)
	dataPath := snapshotPath(t, b)
	listEntitiesAgain(t, dataPath, "CashFlowTransactionEntry")

	_, err := importResolvingEntities(t, &fakeStore{}, dataPath)

	assert.Equal(t,
		"the snapshot lists the CashFlowTransactionEntry entity more than once, so quarry cannot tell which records are its",
		importReason(t, err))
}

func Test_import_refuses_when_the_renumbered_cashflowtransactionentry_is_listed_twice(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder().WithInsertedEntity("AccountGroup", 2)
	taggedSplit(b)
	dataPath := snapshotPath(t, b)
	listEntitiesAgain(t, dataPath, "CashFlowTransactionEntry")

	_, err := importResolvingEntities(t, &fakeStore{}, dataPath)

	assert.Equal(t,
		"the snapshot lists the CashFlowTransactionEntry entity more than once, so quarry cannot tell which records are its",
		importReason(t, err))
}

func Test_import_propagates_a_fault_reading_the_renumbered_join_table(t *testing.T) {
	t.Parallel()
	b := v9fixture.NewBuilder().WithInsertedEntity("AccountGroup", 2)
	taggedSplit(b)
	srv := importer.NewServer(
		importer.WithStore(&fakeStore{}), importer.WithEntityResolver(v9.ResolveName),
		importer.WithSourceOpener(openerFailingOn("Z_16USERTAGS", errSourceBoom)))

	_, err := srv.Import(t.Context(), store.SnapshotRef{Path: snapshotPath(t, b)})

	require.ErrorIs(t, err, errSourceBoom)
	require.ErrorContains(t, err, "read split tags")
}
