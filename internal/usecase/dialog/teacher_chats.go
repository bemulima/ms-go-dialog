package dialog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/bemulima/ms-go-dialog/internal/domain/repository"
	"github.com/google/uuid"
)

func chatTitle(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.ValidString(s) && utf8.RuneCountInString(s) <= 100 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Resolve the trusted teacher and space from an existing owned general chat.
// A client cannot supply an actor, a course context or a teacher binding.
func (s Service) chatAnchor(ctx context.Context, actor domain.Actor, id uuid.UUID) (domain.Dialog, error) {
	if s.TeacherChats == nil || s.TeacherDialogs == nil {
		return domain.Dialog{}, domain.ErrFeatureDisabled
	}
	view, err := s.Get(ctx, actor, id)
	if err != nil {
		return domain.Dialog{}, err
	}
	item := view.Dialog
	if item.Type != domain.DialogTypeTeacher || item.StudentID != actor.UserID || item.TeacherContextType != domain.TeacherContextGeneralTeacher || item.ContextID != nil {
		return domain.Dialog{}, domain.ErrForbidden
	}
	return item, nil
}

func (s Service) ListTeacherChats(ctx context.Context, actor domain.Actor, id uuid.UUID) ([]repository.TeacherChat, error) {
	anchor, err := s.chatAnchor(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return s.TeacherChats.ListTeacherChats(ctx, anchor)
}

func (s Service) CreateTeacherChat(ctx context.Context, actor domain.Actor, id, key uuid.UUID, title string) (repository.TeacherChat, error) {
	return s.CreateLinkedChat(ctx, actor, id, key, title, uuid.Nil)
}

func (s Service) CreateLinkedChat(ctx context.Context, actor domain.Actor, id, key uuid.UUID, title string, prompt uuid.UUID) (repository.TeacherChat, error) {
	return s.CreateChatWithMode(ctx, actor, id, key, title, prompt, false)
}
func (s Service) CreateChatWithMode(ctx context.Context, actor domain.Actor, id, key uuid.UUID, title string, prompt uuid.UUID, temporary bool) (repository.TeacherChat, error) {
	var result repository.TeacherChat
	if temporary && prompt != uuid.Nil {
		return result, domain.ErrValidation
	}
	if key == uuid.Nil || !chatTitle(title) {
		return result, domain.ErrValidation
	}
	payload := title
	if temporary {
		payload += "\x00temporary"
	}
	if prompt != uuid.Nil {
		payload += "\x00" + id.String() + prompt.String()
	}
	digest := sha256.Sum256([]byte(payload))
	if err := actor.Validate(); err != nil {
		return result, err
	}
	if s.Participants != nil {
		if err := s.Participants.RequireActiveUsers(ctx, []uuid.UUID{actor.UserID}); err != nil {
			return result, err
		}
	}
	err := s.Tx.WithinTransaction(ctx, func(tx context.Context) error {
		anchor, err := s.chatAnchor(tx, actor, id)
		if err != nil {
			return err
		}
		if err = s.TeacherDialogs.LockTeacherContext(tx, anchor.SpaceID, anchor.StudentID, anchor.PersonalTeacherID, anchor.TeacherContextType, nil); err != nil {
			return err
		}
		existing, oldDigest, err := s.TeacherChats.FindTeacherChat(tx, anchor, key)
		if err == nil {
			if !bytes.Equal(oldDigest, digest[:]) {
				return domain.ErrIdempotencyConflict
			}
			result = existing
			return nil
		}
		if !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		space, err := s.Spaces.GetByID(tx, anchor.SpaceID)
		if err != nil {
			return err
		}
		if !space.Policy.AllowPersonal || space.Status != domain.SpaceStatusActive || anchor.Status != domain.DialogStatusActive {
			return domain.ErrForbidden
		}
		now := s.now()
		item := domain.Dialog{TeacherTemporary: temporary, ID: s.newID(), SpaceID: anchor.SpaceID, Type: domain.DialogTypeTeacher, Status: domain.DialogStatusActive, StudentID: actor.UserID, PersonalTeacherID: anchor.PersonalTeacherID, TeacherContextType: anchor.TeacherContextType, CreatedBy: actor.UserID, Version: 1, MemberCount: 1, MaxEventSequence: 1, CreatedAt: now, UpdatedAt: now}
		if err = item.Validate(); err != nil {
			return err
		}
		if err = s.TeacherChats.CreateTeacherChat(tx, item, key, title, digest[:]); err != nil {
			return err
		}
		if prompt != uuid.Nil {
			if err = s.TeacherChats.GrantStudyTransfer(tx, anchor, item.ID, prompt); err != nil {
				return err
			}
		}
		member := newMember(item.ID, actor.UserID, domain.MemberRoleMember, actor.UserID, 1, now)
		if err = s.Members.Create(tx, member); err != nil {
			return err
		}
		if err = s.addCreatedEvent(tx, item, []domain.Member{member}, now); err != nil {
			return err
		}
		result = repository.TeacherChat{Temporary: temporary, TransferOff: temporary, ID: item.ID, Title: title, Revision: 1}
		return nil
	})
	return result, err
}

func (s Service) UpdateTeacherChat(ctx context.Context, actor domain.Actor, id uuid.UUID, revision int, title *string, archived *bool) error {
	return s.ChangeChat(ctx, actor, id, revision, title, archived, nil)
}
func (s Service) ChangeChat(ctx context.Context, actor domain.Actor, id uuid.UUID, revision int, title *string, archived, off *bool) error {
	if revision < 1 || title == nil && archived == nil && off == nil || title != nil && !chatTitle(*title) {
		return domain.ErrValidation
	}
	if err := actor.Validate(); err != nil {
		return err
	}
	return s.Tx.WithinTransaction(ctx, func(tx context.Context) error {
		if _, err := s.chatAnchor(tx, actor, id); err != nil {
			return err
		}
		if err := s.TeacherChats.UpdateTeacherChat(tx, id, title, revision); err != nil {
			return err
		}
		if off != nil {
			if err := s.TeacherChats.SetTransferOff(tx, id, *off); err != nil {
				return err
			}
		}
		if archived == nil {
			return nil
		}
		member, err := s.Members.GetForUpdate(tx, id, actor.UserID)
		if err != nil {
			return err
		}
		if member.Status != domain.MemberStatusActive {
			return domain.ErrForbidden
		}
		now := s.now()
		member.UpdatedAt = now
		member.ArchivedAt = nil
		if *archived {
			member.ArchivedAt = &now
		}
		return s.Members.Update(tx, member)
	})
}

// StudyTransfer is called after the private Teacher request has been authorized.
func (s Service) StudyTransfer(ctx context.Context, target domain.Dialog) (*repository.StudyTransfer, error) {
	if target.TeacherTransferOff || target.TeacherTemporary || s.TeacherChats == nil || target.Type != domain.DialogTypeTeacher || target.Status != domain.DialogStatusActive || target.TeacherContextType != domain.TeacherContextGeneralTeacher || target.ContextID != nil {
		return nil, nil
	}
	return s.TeacherChats.ReadStudyTransfer(ctx, target)
}

func (s Service) RemoveTeacherChat(ctx context.Context, actor domain.Actor, id uuid.UUID, revision int) error {
	if revision < 1 || id == uuid.Nil {
		return domain.ErrValidation
	}
	return s.Tx.WithinTransaction(ctx, func(tx context.Context) error {
		if _, err := s.chatAnchor(tx, actor, id); err != nil {
			return err
		}
		return s.TeacherChats.HideTeacherChat(tx, id, actor.UserID, revision)
	})
}

func (s Service) CheckStudyAccess(ctx context.Context, id, student uuid.UUID) error {
	return s.CheckMemoryAccess(ctx, id, student, false)
}
func (s Service) CheckMemoryAccess(ctx context.Context, id, student uuid.UUID, transfer bool) error {
	if id == uuid.Nil || student == uuid.Nil {
		return domain.ErrValidation
	}
	v, err := s.Get(ctx, domain.Actor{UserID: student, Role: "STUDENT"}, id)
	if err != nil {
		return err
	}
	d, m := v.Dialog, v.CurrentMember
	if d.Type != domain.DialogTypeTeacher || d.Status != domain.DialogStatusActive || d.StudentID != student || d.ContextID != nil || d.TeacherContextType != domain.TeacherContextGeneralTeacher || d.TeacherTemporary || (transfer && d.TeacherTransferOff) || m.UserID != student || m.Status != domain.MemberStatusActive || m.ArchivedAt != nil || m.HistoryFromMessageSequence != 0 {
		return domain.ErrForbidden
	}
	return nil
}
