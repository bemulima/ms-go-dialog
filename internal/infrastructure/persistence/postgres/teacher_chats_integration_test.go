package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/bemulima/ms-go-dialog/internal/domain/repository"
	dialoguc "github.com/bemulima/ms-go-dialog/internal/usecase/dialog"
	msg "github.com/bemulima/ms-go-dialog/internal/usecase/message"
	"github.com/google/uuid"
)

func TestTCI04TeacherChats(t *testing.T) {
	url := os.Getenv("DIALOG_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires disposable Dialog PostgreSQL")
	}
	ctx := context.Background()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	pool, err := Connect(ctx, url)
	check(err)
	defer pool.Close()
	spaces := SpaceRepository{Pool: pool}
	dialogs := DialogRepository{Pool: pool}
	members := MemberRepository{Pool: pool}
	tx := TransactionManager{Pool: pool}
	outbox := OutboxRepository{Pool: pool}
	s := dialoguc.Service{Spaces: spaces, Dialogs: dialogs, TeacherDialogs: dialogs, TeacherChats: dialogs, Members: members, Tx: tx, Outbox: outbox}
	owner := domain.Actor{UserID: uuid.New(), Role: "STUDENT"}
	teacher := uuid.New()
	now := time.Now().UTC()
	space := domain.Space{ID: uuid.New(), Key: "chat-" + uuid.NewString(), Name: "Integration", Status: domain.SpaceStatusActive, AllowedOrigins: []string{"https://client.example"}, Policy: domain.DefaultPolicy(), CreatedBy: owner.UserID, CreatedAt: now, UpdatedAt: now}
	check(spaces.Create(ctx, space))
	input := dialoguc.EnsureTeacherInput{SpaceKey: space.Key, StudentID: owner.UserID, PersonalTeacherID: teacher, ContextType: domain.TeacherContextGeneralTeacher}
	original, err := s.EnsureTeacher(ctx, input)
	check(err)
	anchor := original.View.Dialog.ID
	key := uuid.New()
	type outcome struct {
		id  uuid.UUID
		err error
	}
	results := make(chan outcome, 2)
	for i := 0; i < 2; i++ {
		go func() { c, e := s.CreateTeacherChat(ctx, owner, anchor, key, "Python"); results <- outcome{c.ID, e} }()
	}
	first, replay := <-results, <-results
	check(first.err)
	check(replay.err)
	if first.id != replay.id || first.id == anchor {
		t.Fatal("creation was not idempotent")
	}
	if _, err = s.CreateTeacherChat(ctx, owner, anchor, key, "Go"); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatal(err)
	}
	other, err := s.CreateTeacherChat(ctx, owner, anchor, uuid.New(), "Go")
	check(err)
	outsider := domain.Actor{UserID: uuid.New(), Role: "STUDENT"}
	if _, err = s.ListTeacherChats(ctx, outsider, first.id); err == nil {
		t.Fatal("foreign history")
	}
	if _, err = s.CreateTeacherChat(ctx, outsider, anchor, uuid.New(), "other"); err == nil {
		t.Fatal("foreign creation")
	}
	name := "Python basics"
	archive := true
	check(s.UpdateTeacherChat(ctx, owner, first.id, 1, &name, &archive))
	if err = s.UpdateTeacherChat(ctx, owner, first.id, 1, &name, nil); !errors.Is(err, domain.ErrMessageConflict) {
		t.Fatal(err)
	}
	if err = s.UpdateTeacherChat(ctx, outsider, first.id, 2, &name, nil); err == nil {
		t.Fatal("foreign rename")
	}
	list, err := s.ListTeacherChats(ctx, owner, anchor)
	check(err)
	if len(list) != 3 || list[2].Title != name || !list[2].Archived || list[2].Primary {
		t.Fatalf("bad list %+v", list)
	}
	visible, e := s.List(ctx, owner, repository.DialogListQuery{Limit: 10})
	check(e)
	if len(visible) != 2 {
		t.Fatalf("archived chat in active list: %d", len(visible))
	}
	archived, e := s.Get(ctx, owner, first.id)
	check(e)
	if archived.Dialog.TeacherChatTitle == nil || *archived.Dialog.TeacherChatTitle != name || archived.CurrentMember.ArchivedAt == nil {
		t.Fatal("archived link or title lost")
	}
	retry, e := s.CreateTeacherChat(ctx, owner, anchor, key, "Python")
	check(e)
	if retry.ID != first.id || retry.Title != name || !retry.Archived {
		t.Fatal("replay overwrote edits")
	}
	archive = false
	check(s.UpdateTeacherChat(ctx, owner, first.id, 2, nil, &archive))
	again, err := s.EnsureTeacher(ctx, input)
	check(err)
	if again.Created || again.View.Dialog.ID != anchor {
		t.Fatal("default changed")
	}
	messages := MessageRepository{Pool: pool}
	ms := msg.Service{Spaces: spaces, Dialogs: dialogs, Members: members, Messages: messages, TeacherMessages: messages, Attachments: AttachmentRepository{Pool: pool}, Outbox: outbox, Blocks: BlockRepository{Pool: pool}, Tx: tx, TeacherOrderingV2Enabled: true}
	ids := []uuid.UUID{first.id, other.ID}
	for _, id := range ids {
		go func(id uuid.UUID) {
			request, e := ms.Create(ctx, owner, msg.CreateInput{DialogID: id, Body: "start", IdempotencyKey: uuid.New()})
			if e != nil {
				results <- outcome{err: e}
				return
			}
			reply, e := ms.AppendTeacherResponse(ctx, msg.AppendTeacherResponseInput{DialogID: id, PersonalTeacherID: teacher, SourceMessageID: request.View.Message.ID, IdempotencyKey: uuid.New(), Body: id.String()})
			results <- outcome{reply.View.Message.ID, e}
		}(id)
	}
	for range ids {
		result := <-results
		check(result.err)
		m, e := messages.GetByID(ctx, result.id)
		check(e)
		wrong := first.id
		if wrong == m.DialogID {
			wrong = other.ID
		}
		if _, err := ms.AppendTeacherResponse(ctx, msg.AppendTeacherResponseInput{DialogID: wrong, PersonalTeacherID: teacher, SourceMessageID: *m.ReplyToMessageID, IdempotencyKey: uuid.New(), Body: "wrong"}); !errors.Is(err, domain.ErrMessageNotFound) {
			t.Fatalf("foreign source accepted: %v", err)
		}
		if m.Body != m.DialogID.String() {
			t.Fatal("misrouted reply")
		}
	}
	for _, id := range ids {
		item, e := dialogs.GetByID(ctx, id)
		check(e)
		if item.MaxTeacherTurnSequence != 1 || item.MaxMessageSequence != 2 {
			t.Fatal("shared ordering")
		}
		g, e := dialogs.ReadStudyTransfer(ctx, item)
		check(e)
		if g != nil {
			t.Fatal("implicit grant")
		}
		entries, e := s.ListTeacherChats(ctx, owner, id)
		check(e)
		var prompt *uuid.UUID
		for _, c := range entries {
			if c.ID == id {
				prompt = c.PromptID
			}
		}
		if prompt == nil {
			t.Fatal("missing source")
		}
		k := uuid.New()
		if _, e = s.CreateLinkedChat(ctx, owner, anchor, k, "C", *prompt); !errors.Is(e, domain.ErrMessageConflict) {
			t.Fatalf("wrong chat %v", e)
		}
		linked, e := s.CreateLinkedChat(ctx, owner, id, k, "C", *prompt)
		check(e)
		if _, e = s.CreateTeacherChat(ctx, owner, id, k, "C"); !errors.Is(e, domain.ErrIdempotencyConflict) {
			t.Fatal("consent mismatch")
		}
		target, e := dialogs.GetByID(ctx, linked.ID)
		check(e)
		g, e = dialogs.ReadStudyTransfer(ctx, target)
		check(e)
		if g == nil || g.SourceID != id || g.PromptID != *prompt {
			t.Fatal("bad transfer")
		}
		_, e = ms.Create(ctx, owner, msg.CreateInput{DialogID: id, Body: "new", IdempotencyKey: uuid.New()})
		check(e)
		g, e = dialogs.ReadStudyTransfer(ctx, target)
		check(e)
		if g != nil {
			t.Fatal("stale grant")
		}
	}

	tempKey := uuid.New()
	temp, e := s.CreateChatWithMode(ctx, owner, anchor, tempKey, "Temporary", uuid.Nil, true)
	check(e)
	stored, e := dialogs.GetByID(ctx, temp.ID)
	check(e)
	if !stored.TeacherTemporary || !temp.TransferOff || !temp.Temporary {
		t.Fatal("missing temporary mode")
	}
	if _, e = s.CreateTeacherChat(ctx, owner, anchor, tempKey, "Temporary"); !errors.Is(e, domain.ErrIdempotencyConflict) {
		t.Fatalf("mode mismatch: %v", e)
	}
	off := false
	if e = s.ChangeChat(ctx, owner, temp.ID, temp.Revision, nil, nil, &off); !errors.Is(e, domain.ErrMessageConflict) {
		t.Fatalf("enabled temporary transfer: %v", e)
	}

	check(s.CheckStudyAccess(ctx, anchor, owner.UserID))
	if s.CheckStudyAccess(ctx, temp.ID, owner.UserID) == nil || s.CheckStudyAccess(ctx, anchor, uuid.New()) == nil {
		t.Fatal("unexpected access")
	}
	if s.RemoveTeacherChat(ctx, owner, anchor, 1) == nil {
		t.Fatal("removed primary")
	}
	check(s.RemoveTeacherChat(ctx, owner, temp.ID, temp.Revision))
	if _, e = s.Get(ctx, owner, temp.ID); e == nil {
		t.Fatal("removed chat visible")
	}
}
