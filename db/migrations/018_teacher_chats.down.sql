LOCK TABLE dialog IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM dialog WHERE teacher_chat_key IS NOT NULL OR teacher_chat_revision<>1) THEN
  RAISE EXCEPTION 'Retained teacher chats require migration 018';
 END IF;
END $$;
DROP INDEX uq_dialog_teacher_context;
DROP INDEX uq_dialog_teacher_chat_key;
ALTER TABLE dialog DROP CONSTRAINT chk_teacher_chat, DROP COLUMN teacher_chat_revision, DROP COLUMN teacher_chat_title,
 DROP COLUMN teacher_chat_digest, DROP COLUMN teacher_chat_key;
CREATE UNIQUE INDEX uq_dialog_teacher_context ON dialog(space_id,student_id,personal_teacher_id,teacher_context_type,
 COALESCE(context_id,'00000000-0000-0000-0000-000000000000'::uuid)) WHERE type=3;
