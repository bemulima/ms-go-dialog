package postgres

import (
	"context"
	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/bemulima/ms-go-dialog/internal/domain/repository"
	"github.com/google/uuid"
)

const chatFields = `d.id,COALESCE(d.teacher_chat_title,''),m.archived_at IS NOT NULL,d.teacher_chat_key IS NULL,d.teacher_chat_revision,d.teacher_temporary,d.teacher_transfer_off,
 (SELECT g.source_id FROM dialog_study_transfer g JOIN dialog s ON s.id=g.source_id
 JOIN dialog_member sm ON sm.dialog_id=s.id AND sm.user_id=d.student_id AND sm.status=1
 WHERE g.target_id=d.id AND s.student_id=d.student_id AND s.space_id=d.space_id AND s.personal_teacher_id=d.personal_teacher_id
 AND s.status=1 AND sm.archived_at IS NULL AND sm.history_from_message_sequence=0
 AND m.archived_at IS NULL AND m.history_from_message_sequence=0 AND NOT s.teacher_transfer_off AND NOT d.teacher_transfer_off AND s.teacher_chat_revision=g.source_revision AND s.max_event_sequence=g.source_sequence),
 (SELECT p.id FROM dialog_message p JOIN dialog_message q ON q.dialog_id=p.dialog_id AND q.id=p.reply_to_message_id
 WHERE NOT d.teacher_transfer_off AND p.dialog_id=d.id AND p.id=d.last_message_id AND p.status=1 AND p.author_type='personal_teacher'
 AND p.personal_teacher_id=d.personal_teacher_id AND q.status=1 AND q.sender_id=d.student_id AND q.channel='web'
 AND q.content_anchor IS NULL AND q.learning_action_id IS NULL AND m.archived_at IS NULL AND d.status=1
 AND m.history_from_message_sequence=0)`
const chatScope = ` FROM dialog d JOIN dialog_member m ON m.dialog_id=d.id AND m.user_id=d.student_id AND m.status=1
 WHERE d.type=3 AND d.teacher_context_type='general_teacher' AND d.space_id=$1 AND d.student_id=$2 AND d.personal_teacher_id=$3 AND d.status<>$4`

func (r DialogRepository) ListTeacherChats(ctx context.Context, anchor domain.Dialog) ([]repository.TeacherChat, error) {
	rows, err := runner(ctx, r.Pool).Query(ctx, `SELECT `+chatFields+chatScope+` ORDER BY m.archived_at IS NOT NULL,d.last_message_at DESC NULLS LAST,d.created_at DESC,d.id`, anchor.SpaceID, anchor.StudentID, anchor.PersonalTeacherID, domain.DialogStatusHidden)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []repository.TeacherChat{}
	for rows.Next() {
		var c repository.TeacherChat
		if err := rows.Scan(&c.ID, &c.Title, &c.Archived, &c.Primary, &c.Revision, &c.Temporary, &c.TransferOff, &c.SourceID, &c.PromptID); err != nil {
			return nil, err
		}
		items = append(items, c)
	}
	return items, rows.Err()
}
func (r DialogRepository) FindTeacherChat(ctx context.Context, anchor domain.Dialog, key uuid.UUID) (repository.TeacherChat, []byte, error) {
	var c repository.TeacherChat
	var digest []byte
	err := runner(ctx, r.Pool).QueryRow(ctx, `SELECT `+chatFields+`,d.teacher_chat_digest`+chatScope+` AND d.teacher_chat_key=$5`, anchor.SpaceID, anchor.StudentID, anchor.PersonalTeacherID, domain.DialogStatusHidden, key).Scan(&c.ID, &c.Title, &c.Archived, &c.Primary, &c.Revision, &c.Temporary, &c.TransferOff, &c.SourceID, &c.PromptID, &digest)
	return c, digest, mapError(err)
}
func (r DialogRepository) UpdateTeacherChat(ctx context.Context, id uuid.UUID, title *string, revision int) error {
	tag, err := runner(ctx, r.Pool).Exec(ctx, `UPDATE dialog SET teacher_chat_title=COALESCE($2,teacher_chat_title),teacher_chat_revision=teacher_chat_revision+1 WHERE id=$1 AND type=3 AND teacher_context_type='general_teacher' AND status=1 AND teacher_chat_revision=$3`, id, title, revision)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrMessageConflict
	}
	return nil
}

// Only a visible, unanchored web exchange may be selected. Recheck the
// source at use time so a changed transcript cannot silently expand consent.
const transferable = ` FROM dialog d
 JOIN dialog_member m ON m.dialog_id=d.id AND m.user_id=d.student_id AND m.status=1
 JOIN dialog_message p ON p.dialog_id=d.id AND p.id=d.last_message_id
 JOIN dialog_message q ON q.dialog_id=d.id AND q.id=p.reply_to_message_id
 WHERE NOT d.teacher_transfer_off AND d.type=3 AND d.teacher_context_type='general_teacher' AND d.status=1
 AND d.space_id=$1 AND d.student_id=$2 AND d.personal_teacher_id=$3
 AND m.archived_at IS NULL AND m.history_from_message_sequence=0
 AND p.status=1 AND p.author_type='personal_teacher' AND p.personal_teacher_id=d.personal_teacher_id
 AND q.status=1 AND q.sender_id=d.student_id AND q.channel='web'
 AND q.content_anchor IS NULL AND q.learning_action_id IS NULL`

func (r DialogRepository) GrantStudyTransfer(ctx context.Context, a domain.Dialog, target, prompt uuid.UUID) error {
	tag, err := runner(ctx, r.Pool).Exec(ctx, `INSERT INTO dialog_study_transfer(target_id,source_id,prompt_id,source_revision,source_sequence)
 SELECT $4,d.id,p.id,d.teacher_chat_revision,d.max_event_sequence`+transferable+` AND d.id=$5 AND p.id=$6 FOR SHARE OF d`, a.SpaceID, a.StudentID, a.PersonalTeacherID, target, a.ID, prompt)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrMessageConflict
	}
	return nil
}
func (r DialogRepository) ReadStudyTransfer(ctx context.Context, a domain.Dialog) (*repository.StudyTransfer, error) {
	if a.TeacherTransferOff || a.TeacherTemporary {
		return nil, nil
	}
	var g repository.StudyTransfer
	err := runner(ctx, r.Pool).QueryRow(ctx, `SELECT d.id,p.id`+transferable+` AND EXISTS (
 SELECT 1 FROM dialog_study_transfer g JOIN dialog t ON t.id=g.target_id
 JOIN dialog_member tm ON tm.dialog_id=t.id AND tm.user_id=t.student_id
 WHERE NOT t.teacher_transfer_off AND g.target_id=$4 AND g.source_id=d.id AND g.prompt_id=p.id
 AND g.source_revision=d.teacher_chat_revision AND g.source_sequence=d.max_event_sequence
 AND t.type=3 AND t.teacher_context_type='general_teacher' AND t.status=1 AND t.space_id=d.space_id
 AND t.student_id=d.student_id AND t.personal_teacher_id=d.personal_teacher_id AND tm.status=1 AND tm.history_from_message_sequence=0 AND tm.archived_at IS NULL)`, a.SpaceID, a.StudentID, a.PersonalTeacherID, a.ID).Scan(&g.SourceID, &g.PromptID)
	if err != nil {
		if mapError(err) == domain.ErrNotFound {
			return nil, nil
		}
		return nil, mapError(err)
	}
	return &g, nil
}

func (r DialogRepository) SetTransferOff(ctx context.Context, id uuid.UUID, off bool) error {
	db := runner(ctx, r.Pool)
	tag, err := db.Exec(ctx, `UPDATE dialog SET teacher_transfer_off=$2 WHERE id=$1 AND NOT teacher_temporary AND type=3 AND teacher_context_type='general_teacher'`, id, off)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrMessageConflict
	}
	if off {
		_, err = db.Exec(ctx, `DELETE FROM dialog_study_transfer WHERE target_id=$1 OR source_id=$1`, id)
		if err != nil {
			return mapError(err)
		}
	}
	return nil
}

func (r DialogRepository) HideTeacherChat(ctx context.Context, id, student uuid.UUID, revision int) error {
	db := runner(ctx, r.Pool)
	tag, err := db.Exec(ctx, `UPDATE dialog SET status=$4, teacher_transfer_off=true, teacher_chat_revision=teacher_chat_revision+1, version=version+1,updated_at=now()
 WHERE id=$1 AND student_id=$2 AND teacher_chat_revision=$3 AND teacher_chat_key IS NOT NULL AND type=3 AND teacher_context_type='general_teacher' AND status=1`, id, student, revision, domain.DialogStatusHidden)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return domain.ErrMessageConflict
	}
	_, err = db.Exec(ctx, `DELETE FROM dialog_study_transfer WHERE target_id=$1 OR source_id=$1`, id)
	if err != nil {
		return mapError(err)
	}
	return nil
}
