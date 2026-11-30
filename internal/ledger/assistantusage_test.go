package ledger_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cwnelson/fangorn/internal/ledger"
	"github.com/cwnelson/fangorn/internal/testdb"
)

func TestRecordAssistantUsage(t *testing.T) {
	db := testdb.Open(t)
	svc := ledger.New(db)
	ctx := context.Background()
	hh := testdb.Household(t, db, "America/Denver")
	other := testdb.Household(t, db, "America/Denver")

	chat, err := svc.CreateChat(ctx, hh)
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := svc.CreateChat(ctx, other)
	if err != nil {
		t.Fatal(err)
	}

	u := ledger.AssistantUsage{
		ChatID: chat.ID, MessageID: "msg_a", Model: "claude-opus-5", Round: 2, StopReason: "tool_use",
		InputTokens: 12, OutputTokens: 3456, CacheCreationInputTokens: 789, CacheReadInputTokens: 10000,
		Raw: json.RawMessage(`{"input_tokens":12,"iterations":[]}`),
	}
	if err := svc.RecordAssistantUsage(ctx, hh, u); err != nil {
		t.Fatal(err)
	}
	// Another household's chat isn't linked, but the cost is still kept.
	u.ChatID, u.MessageID, u.StopReason, u.Raw = theirs.ID, "msg_b", "", nil
	if err := svc.RecordAssistantUsage(ctx, hh, u); err != nil {
		t.Fatal(err)
	}

	rows, err := db.QueryContext(ctx,
		`SELECT message_id, chat_id, round, stop_reason, input_tokens, output_tokens,
		        cache_creation_input_tokens, cache_read_input_tokens, usage ? 'iterations'
		 FROM assistant_usage WHERE household_id = $1 ORDER BY id`, hh)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type row struct {
		msg        string
		chat       *int
		round      int
		stop       *string
		in, out    int64
		cw, cr     int64
		iterations bool
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.msg, &r.chat, &r.round, &r.stop, &r.in, &r.out, &r.cw, &r.cr, &r.iterations); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	if len(got) != 2 {
		t.Fatalf("rows = %d, want 2", len(got))
	}
	a, b := got[0], got[1]
	if a.chat == nil || *a.chat != chat.ID || a.round != 2 || a.stop == nil || *a.stop != "tool_use" ||
		a.in != 12 || a.out != 3456 || a.cw != 789 || a.cr != 10000 || !a.iterations {
		t.Errorf("first row = %+v", a)
	}
	if b.chat != nil || b.stop != nil || b.iterations {
		t.Errorf("second row = %+v, want no chat, no stop reason, empty usage", b)
	}
}
