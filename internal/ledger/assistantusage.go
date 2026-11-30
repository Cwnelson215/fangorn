package ledger

import (
	"context"
	"encoding/json"
	"fmt"
)

// AssistantUsage is what one Messages API request behind Ask was billed for.
type AssistantUsage struct {
	ChatID                   int
	MessageID                string
	Model                    string
	Round                    int
	StopReason               string
	InputTokens              int64
	OutputTokens             int64
	CacheCreationInputTokens int64
	CacheReadInputTokens     int64
	// Raw is the API's usage object as received.
	Raw json.RawMessage
}

// RecordAssistantUsage stores one request's token counts. Nothing reads them
// back in the app; they are for finding an expensive question in SQL.
func (s *Service) RecordAssistantUsage(ctx context.Context, householdID int, u AssistantUsage) error {
	raw := u.Raw
	if len(raw) == 0 || !json.Valid(raw) {
		raw = json.RawMessage(`{}`)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO assistant_usage (household_id, chat_id, message_id, model, round, stop_reason,
		                              input_tokens, output_tokens, cache_creation_input_tokens,
		                              cache_read_input_tokens, usage)
		 SELECT $1, c.id, $3, $4, $5, NULLIF($6, ''), $7, $8, $9, $10, $11
		 FROM (SELECT $2::int AS want) w
		 LEFT JOIN chats c ON c.id = w.want AND c.household_id = $1`,
		householdID, u.ChatID, u.MessageID, u.Model, u.Round, u.StopReason,
		u.InputTokens, u.OutputTokens, u.CacheCreationInputTokens, u.CacheReadInputTokens, string(raw))
	if err != nil {
		return fmt.Errorf("recording assistant usage: %w", err)
	}
	return nil
}
