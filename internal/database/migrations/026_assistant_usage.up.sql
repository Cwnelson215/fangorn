-- What each Messages API request behind Ask was billed for, one row per
-- request (an answer that calls tools makes several). Recorded, not shown: it
-- is there to find an expensive question after the fact.
--
-- The token columns are the ones that price a request: input_tokens is the
-- uncached input, the cache columns are written and read prefix, output_tokens
-- includes thinking. usage is the API's whole usage object (fallback
-- iterations, cache TTL detail) for anything the columns don't cover. A chat's
-- rows outlive it so deleting a chat doesn't hide what it cost.
CREATE TABLE assistant_usage (
    id                          BIGSERIAL PRIMARY KEY,
    household_id                INTEGER NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    chat_id                     INTEGER REFERENCES chats(id) ON DELETE SET NULL,
    message_id                  TEXT NOT NULL,
    model                       TEXT NOT NULL,
    round                       INTEGER NOT NULL,
    stop_reason                 TEXT,
    input_tokens                BIGINT NOT NULL DEFAULT 0,
    output_tokens               BIGINT NOT NULL DEFAULT 0,
    cache_creation_input_tokens BIGINT NOT NULL DEFAULT 0,
    cache_read_input_tokens     BIGINT NOT NULL DEFAULT 0,
    usage                       JSONB NOT NULL DEFAULT '{}',
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX assistant_usage_household_created ON assistant_usage (household_id, created_at DESC);
