package postgres

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/bemulima/ms-go-dialog/internal/domain/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DialogRepository struct{ Pool *pgxpool.Pool }

func (r DialogRepository) Create(ctx context.Context, item domain.Dialog) error {
	return r.CreateTeacherChat(ctx, item, uuid.Nil, "", nil)
}

func (r DialogRepository) CreateTeacherChat(ctx context.Context, item domain.Dialog, key uuid.UUID, title string, digest []byte) error {
	_, err := runner(ctx, r.Pool).Exec(ctx, `INSERT INTO dialog (
id, space_id, type, status, personal_key, title, created_by, version, member_count,
student_id, personal_teacher_id, teacher_context_type, context_id,
	message_count, max_message_sequence, max_event_sequence, max_teacher_turn_sequence, last_message_id,
	last_message_at, created_at, updated_at,teacher_chat_key,teacher_chat_title,teacher_chat_digest,teacher_temporary,teacher_transfer_off
) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$25)`,
		item.ID, item.SpaceID, item.Type, item.Status, nullableBytes(item.PersonalKey), nullableString(item.Title),
		item.CreatedBy, item.Version, item.MemberCount, nullableUUID(item.StudentID), nullableUUID(item.PersonalTeacherID), nullableString(string(item.TeacherContextType)), item.ContextID,
		item.MessageCount, item.MaxMessageSequence,
		item.MaxEventSequence, item.MaxTeacherTurnSequence, item.LastMessageID, item.LastMessageAt, item.CreatedAt, item.UpdatedAt, nullableUUID(key), nullableString(title), digest, item.TeacherTemporary)
	return mapError(err)
}

func (r DialogRepository) GetByID(ctx context.Context, id uuid.UUID) (domain.Dialog, error) {
	return scanDialog(runner(ctx, r.Pool).QueryRow(ctx, `SELECT `+dialogColumns+` FROM dialog WHERE id=$1`, id))
}

func (r DialogRepository) GetByIDForUpdate(ctx context.Context, id uuid.UUID) (domain.Dialog, error) {
	return scanDialog(runner(ctx, r.Pool).QueryRow(ctx, `SELECT `+dialogColumns+` FROM dialog WHERE id=$1 FOR UPDATE`, id))
}

func (r DialogRepository) FindPersonalByKey(ctx context.Context, spaceID uuid.UUID, key []byte) (domain.Dialog, error) {
	return scanDialog(runner(ctx, r.Pool).QueryRow(ctx, `SELECT `+dialogColumns+`
FROM dialog WHERE space_id=$1 AND type=1 AND personal_key=$2`, spaceID, key))
}

func (r DialogRepository) LockPersonalKey(ctx context.Context, spaceID uuid.UUID, key []byte) error {
	lockKey := spaceID.String() + ":" + hex.EncodeToString(key)
	_, err := runner(ctx, r.Pool).Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey)
	return err
}

func (r DialogRepository) FindTeacherByContext(ctx context.Context, spaceID, studentID, personalTeacherID uuid.UUID, contextType domain.TeacherContextType, contextID *uuid.UUID) (domain.Dialog, error) {
	return scanDialog(runner(ctx, r.Pool).QueryRow(ctx, `SELECT `+dialogColumns+`
FROM dialog WHERE space_id=$1 AND type=3 AND student_id=$2 AND personal_teacher_id=$3
AND teacher_chat_key IS NULL AND teacher_context_type=$4 AND context_id IS NOT DISTINCT FROM $5`, spaceID, studentID, personalTeacherID, contextType, contextID))
}

func (r DialogRepository) LockTeacherContext(ctx context.Context, spaceID, studentID, personalTeacherID uuid.UUID, contextType domain.TeacherContextType, contextID *uuid.UUID) error {
	contextValue := ""
	if contextID != nil {
		contextValue = contextID.String()
	}
	lockKey := spaceID.String() + ":" + studentID.String() + ":" + personalTeacherID.String() + ":" + string(contextType) + ":" + contextValue
	_, err := runner(ctx, r.Pool).Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey)
	return err
}

func (r DialogRepository) ListForUser(ctx context.Context, query repository.DialogListQuery) ([]repository.DialogListItem, error) {
	if query.UserID == uuid.Nil || query.Limit < 1 {
		return nil, domain.ErrValidation
	}
	base := `SELECT ` + prefixedColumns("d", dialogColumns) + `, ` + prefixedColumns("m", memberColumns) + `
FROM dialog d
JOIN dialog_member m ON m.dialog_id=d.id
JOIN dialog_space s ON s.id=d.space_id AND s.status=1
WHERE m.user_id=$1 AND m.status=1 AND d.status<>3 AND (d.type<>3 OR m.archived_at IS NULL) AND NOT EXISTS(SELECT 1 FROM dialog_mentor_binding mb WHERE mb.dialog_id=d.id AND mb.source_kind='COHORT')`
	args := []any{query.UserID}
	if query.SpaceID != nil {
		args = append(args, *query.SpaceID)
		base += fmt.Sprintf(" AND d.space_id=$%d", len(args))
	}
	if query.After != nil {
		args = append(args, query.After.ActivityAt, query.After.ID)
		base += fmt.Sprintf(" AND (COALESCE((SELECT max(dm.created_at) FROM dialog_message dm WHERE dm.dialog_id=d.id AND dm.mentor_binding_id IS NULL AND dm.status<>3),d.created_at),d.id)<($%d,$%d)", len(args)-1, len(args))
	}
	args = append(args, query.Limit)
	base += fmt.Sprintf(" ORDER BY COALESCE((SELECT max(dm.created_at) FROM dialog_message dm WHERE dm.dialog_id=d.id AND dm.mentor_binding_id IS NULL AND dm.status<>3),d.created_at) DESC,d.id DESC LIMIT $%d", len(args))
	rows, err := runner(ctx, r.Pool).Query(ctx, base, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]repository.DialogListItem, 0)
	for rows.Next() {
		item, member, err := scanDialogAndMember(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, repository.DialogListItem{Dialog: item, Member: member})
	}
	return result, rows.Err()
}

func (r DialogRepository) UpdateState(ctx context.Context, item domain.Dialog, expectedVersion int) error {
	command, err := runner(ctx, r.Pool).Exec(ctx, `UPDATE dialog SET
status=$1, title=$2, version=$3, member_count=$4, message_count=$5,
	max_message_sequence=$6, max_event_sequence=$7, max_teacher_turn_sequence=$8, last_message_id=$9,
	last_message_at=$10, updated_at=$11 WHERE id=$12 AND version=$13`,
		item.Status, nullableString(item.Title), item.Version, item.MemberCount, item.MessageCount,
		item.MaxMessageSequence, item.MaxEventSequence, item.MaxTeacherTurnSequence, item.LastMessageID, item.LastMessageAt,
		item.UpdatedAt, item.ID, expectedVersion)
	if err != nil {
		return mapError(err)
	}
	if command.RowsAffected() == 0 {
		return domain.ErrMessageConflict
	}
	return nil
}

func (r DialogRepository) ListAdmin(ctx context.Context, query repository.AdminDialogListQuery) ([]domain.Dialog, error) {
	base := `SELECT ` + dialogColumns + ` FROM dialog WHERE true`
	args := []any{}
	if query.SpaceID != nil {
		args = append(args, *query.SpaceID)
		base += fmt.Sprintf(" AND space_id=$%d", len(args))
	}
	if query.Status != nil {
		args = append(args, *query.Status)
		base += fmt.Sprintf(" AND status=$%d", len(args))
	}
	args = append(args, query.Limit, query.Offset)
	base += fmt.Sprintf(" ORDER BY updated_at DESC,id DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	rows, err := runner(ctx, r.Pool).Query(ctx, base, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.Dialog, 0)
	for rows.Next() {
		item, err := scanDialog(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func scanDialogAndMember(row interface{ Scan(...any) error }) (domain.Dialog, domain.Member, error) {
	var item domain.Dialog
	var member domain.Member
	var title *string
	var studentID, personalTeacherID *uuid.UUID
	var teacherContextType *string
	err := row.Scan(
		&item.ID, &item.SpaceID, &item.Type, &item.Status, &item.PersonalKey, &title,
		&item.CreatedBy, &item.Version, &item.MemberCount, &studentID, &personalTeacherID, &teacherContextType, &item.ContextID, &item.MessageCount,
		&item.MaxMessageSequence, &item.MaxEventSequence, &item.MaxTeacherTurnSequence, &item.LastMessageID, &item.LastMessageAt,
		&item.CreatedAt, &item.UpdatedAt, &item.TeacherChatTitle, &item.TeacherTemporary, &item.TeacherTransferOff, &item.TeacherChatKey,
		&member.DialogID, &member.UserID, &member.Role, &member.Status,
		&member.HistoryFromMessageSequence, &member.LastReadMessageSequence, &member.UnreadCount,
		&member.LastEventSequence, &member.LastReadAt, &member.MutedUntil, &member.ArchivedAt,
		&member.AddedBy, &member.JoinedAt, &member.LeftAt, &member.UpdatedAt,
	)
	if title != nil {
		item.Title = *title
	}
	if studentID != nil {
		item.StudentID = *studentID
	}
	if personalTeacherID != nil {
		item.PersonalTeacherID = *personalTeacherID
	}
	if teacherContextType != nil {
		item.TeacherContextType = domain.TeacherContextType(*teacherContextType)
	}
	return item, member, mapError(err)
}

func prefixedColumns(alias, columns string) string {
	result := ""
	for index, column := range splitColumns(columns) {
		if index > 0 {
			result += ", "
		}
		result += alias + "." + column
	}
	return result
}

func splitColumns(columns string) []string {
	result, current := []string{}, ""
	for _, char := range columns {
		switch char {
		case ',', '\n', '\t', ' ':
			if current != "" {
				result = append(result, current)
				current = ""
			}
		default:
			current += string(char)
		}
	}
	if current != "" {
		result = append(result, current)
	}
	return result
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableBytes(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}

func nullableUUID(value uuid.UUID) any {
	if value == uuid.Nil {
		return nil
	}
	return value
}

var _ repository.DialogRepository = (*DialogRepository)(nil)
var _ repository.TeacherDialogRepository = (*DialogRepository)(nil)
