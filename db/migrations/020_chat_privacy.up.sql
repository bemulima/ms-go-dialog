BEGIN;
ALTER TABLE dialog ADD COLUMN teacher_temporary boolean NOT NULL DEFAULT false,
 ADD COLUMN teacher_transfer_off boolean NOT NULL DEFAULT false,
 ADD CONSTRAINT teacher_privacy_scope CHECK (
 (NOT teacher_temporary OR (teacher_transfer_off AND teacher_chat_key IS NOT NULL))
 AND (NOT teacher_transfer_off OR (type=3 AND teacher_context_type='general_teacher' AND context_id IS NULL)));
COMMIT;
