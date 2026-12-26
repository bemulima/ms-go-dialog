CREATE TABLE dialog_study_transfer (
 target_id UUID PRIMARY KEY REFERENCES dialog(id) ON DELETE CASCADE,
 source_id UUID NOT NULL REFERENCES dialog(id) ON DELETE CASCADE,
 prompt_id UUID NOT NULL,
 source_revision INTEGER NOT NULL CHECK (source_revision>0),
 source_sequence BIGINT NOT NULL CHECK (source_sequence>0),
 granted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CHECK (target_id<>source_id)
);
CREATE INDEX dialog_study_transfer_source ON dialog_study_transfer(source_id);
