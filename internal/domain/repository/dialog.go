package repository

import (
	"context"
	"time"

	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/google/uuid"
)

type DialogCursor struct {
	ActivityAt time.Time
	ID         uuid.UUID
}

type DialogListQuery struct {
	UserID  uuid.UUID
	SpaceID *uuid.UUID
	After   *DialogCursor
	Limit   int
}

type DialogListItem struct {
	Dialog domain.Dialog
	Member domain.Member
}
type AdminDialogListQuery struct {
	SpaceID       *uuid.UUID
	Status        *domain.DialogStatus
	Limit, Offset int
}

type DialogRepository interface {
	Create(ctx context.Context, dialog domain.Dialog) error
	GetByID(ctx context.Context, id uuid.UUID) (domain.Dialog, error)
	GetByIDForUpdate(ctx context.Context, id uuid.UUID) (domain.Dialog, error)
	FindPersonalByKey(ctx context.Context, spaceID uuid.UUID, key []byte) (domain.Dialog, error)
	LockPersonalKey(ctx context.Context, spaceID uuid.UUID, key []byte) error
	ListForUser(ctx context.Context, query DialogListQuery) ([]DialogListItem, error)
	UpdateState(ctx context.Context, dialog domain.Dialog, expectedVersion int) error
	ListAdmin(ctx context.Context, query AdminDialogListQuery) ([]domain.Dialog, error)
}

type TeacherDialogRepository interface {
	FindTeacherByContext(ctx context.Context, spaceID, studentID, personalTeacherID uuid.UUID, contextType domain.TeacherContextType, contextID *uuid.UUID) (domain.Dialog, error)
	LockTeacherContext(ctx context.Context, spaceID, studentID, personalTeacherID uuid.UUID, contextType domain.TeacherContextType, contextID *uuid.UUID) error
}

// TeacherChat metadata belongs to the individual general conversation.
// Its revision is independent of messages and read receipts.
type StudyTransfer struct {
	SourceID uuid.UUID `json:"source_dialog_id"`
	PromptID uuid.UUID `json:"prompt_id"`
}
type TeacherChat struct {
	Temporary   bool       `json:"temporary"`
	TransferOff bool       `json:"transfer_off"`
	SourceID    *uuid.UUID `json:"source_dialog_id,omitempty"`
	PromptID    *uuid.UUID `json:"continuation_prompt,omitempty"`
	ID          uuid.UUID  `json:"id"`
	Title       string     `json:"title"`
	Archived    bool       `json:"archived"`
	Primary     bool       `json:"primary"`
	Revision    int        `json:"revision"`
}
type TeacherChatRepository interface {
	HideTeacherChat(context.Context, uuid.UUID, uuid.UUID, int) error
	SetTransferOff(context.Context, uuid.UUID, bool) error
	GrantStudyTransfer(context.Context, domain.Dialog, uuid.UUID, uuid.UUID) error
	ReadStudyTransfer(context.Context, domain.Dialog) (*StudyTransfer, error)
	ListTeacherChats(context.Context, domain.Dialog) ([]TeacherChat, error)
	FindTeacherChat(context.Context, domain.Dialog, uuid.UUID) (TeacherChat, []byte, error)
	CreateTeacherChat(context.Context, domain.Dialog, uuid.UUID, string, []byte) error
	UpdateTeacherChat(context.Context, uuid.UUID, *string, int) error
}
