ALTER TABLE dialog
 ADD COLUMN teacher_chat_key UUID,
 ADD COLUMN teacher_chat_digest BYTEA,
 ADD COLUMN teacher_chat_title VARCHAR(100),
 ADD COLUMN teacher_chat_revision INTEGER NOT NULL DEFAULT 1,
 ADD CONSTRAINT chk_teacher_chat CHECK (
    teacher_chat_revision > 0 AND
    ((teacher_chat_key IS NULL AND teacher_chat_digest IS NULL) OR
     (teacher_chat_key IS NOT NULL AND teacher_chat_title IS NOT NULL AND teacher_chat_digest IS NOT NULL AND octet_length(teacher_chat_digest)=32))
    AND (teacher_chat_title IS NULL OR (type=3 AND teacher_context_type='general_teacher' AND char_length(btrim(teacher_chat_title))>0))
 );
CREATE UNIQUE INDEX uq_dialog_teacher_chat_key ON dialog(space_id,student_id,personal_teacher_id,teacher_chat_key)
 WHERE teacher_chat_key IS NOT NULL;
DROP INDEX uq_dialog_teacher_context;
CREATE UNIQUE INDEX uq_dialog_teacher_context ON dialog(space_id,student_id,personal_teacher_id,teacher_context_type,
 COALESCE(context_id,'00000000-0000-0000-0000-000000000000'::uuid)) WHERE type=3 AND teacher_chat_key IS NULL;
