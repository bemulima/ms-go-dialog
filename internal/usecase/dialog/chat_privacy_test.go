package dialog

import (
	"context"
	"errors"
	"testing"

	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/bemulima/ms-go-dialog/internal/domain/repository"
	"github.com/google/uuid"
)

type forbiddenTransfer struct {
	repository.TeacherChatRepository
}

func TestTCI13TemporaryChatIsolation(t *testing.T) {
	ctx := context.Background()
	s := Service{TeacherChats: forbiddenTransfer{}}
	actor := domain.Actor{UserID: uuid.New(), Role: "STUDENT"}
	if _, err := s.CreateChatWithMode(ctx, actor, uuid.New(), uuid.New(), "Python", uuid.New(), true); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("temporary continuation: %v", err)
	}
	off := true
	if err := s.ChangeChat(ctx, actor, uuid.New(), 0, nil, nil, &off); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("missing revision: %v", err)
	}
	target := domain.Dialog{TeacherTemporary: true, Type: domain.DialogTypeTeacher, Status: domain.DialogStatusActive, TeacherContextType: domain.TeacherContextGeneralTeacher}
	if grant, err := s.StudyTransfer(ctx, target); err != nil || grant != nil {
		t.Fatalf("temporary transfer: %v, %v", grant, err)
	}
}

func TestTCI14OptOutSkipsSource(t *testing.T) {
	s := Service{TeacherChats: forbiddenTransfer{}}
	d := domain.Dialog{Type: domain.DialogTypeTeacher, Status: domain.DialogStatusActive, TeacherContextType: domain.TeacherContextGeneralTeacher, TeacherTransferOff: true}
	if g, e := s.StudyTransfer(context.Background(), d); e != nil || g != nil {
		t.Fatal(g, e)
	}
}

func TestTCI14Scope(t *testing.T) {
	ctx := context.Background()
	d := domain.Dialog{ID: uuid.New(), StudentID: uuid.New(), SpaceID: uuid.New(), Type: domain.DialogTypeTeacher, Status: domain.DialogStatusActive, TeacherContextType: domain.TeacherContextGeneralTeacher}
	m := domain.Member{DialogID: d.ID, UserID: d.StudentID, Status: domain.MemberStatusActive}
	dialogs := &dialogStore{item: d}
	members := &dialogMemberStore{items: map[uuid.UUID]domain.Member{m.UserID: m}}
	s := Service{Spaces: &dialogSpaceStore{item: domain.Space{ID: d.SpaceID, Status: domain.SpaceStatusActive}}, Dialogs: dialogs, Members: members}
	if err := s.CheckStudyAccess(ctx, d.ID, d.StudentID); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckMemoryAccess(ctx, d.ID, d.StudentID, true); err != nil {
		t.Fatal(err)
	}
	dialogs.item.TeacherTransferOff = true
	if s.CheckMemoryAccess(ctx, d.ID, d.StudentID, true) == nil || s.CheckStudyAccess(ctx, d.ID, d.StudentID) != nil {
		t.Fatal("transfer and local access must be distinct")
	}
	dialogs.item = d
	if s.CheckStudyAccess(ctx, d.ID, uuid.New()) == nil {
		t.Fatal("other student")
	}
	for key, mutate := range map[string]func(*domain.Dialog){
		"space":     func(v *domain.Dialog) { v.SpaceID = uuid.New() },
		"temporary": func(v *domain.Dialog) { v.TeacherTemporary = true },
		"removed":   func(v *domain.Dialog) { v.Status = domain.DialogStatusHidden },
		"scoped":    func(v *domain.Dialog) { id := uuid.New(); v.ContextID = &id },
	} {
		dialogs.item = d
		mutate(&dialogs.item)
		if s.CheckStudyAccess(ctx, d.ID, d.StudentID) == nil {
			t.Fatal(key)
		}
	}
	dialogs.item = d
	m.HistoryFromMessageSequence = 2
	members.items[m.UserID] = m
	if s.CheckStudyAccess(ctx, d.ID, d.StudentID) == nil {
		t.Fatal("history revoked")
	}
}
