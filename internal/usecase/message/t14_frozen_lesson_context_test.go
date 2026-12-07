package message

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/google/uuid"
)

func TestT14FrozenLessonSourceReplayAndProjection(t *testing.T) {
	for _, mode := range []domain.LessonMessageContextMode{domain.LessonMessageContextOverview, domain.LessonMessageContextSelection} {
		t.Run(string(mode), func(t *testing.T) { testT14FrozenLessonSourceReplayAndProjection(t, mode) })
	}
}

func testT14FrozenLessonSourceReplayAndProjection(t *testing.T, mode domain.LessonMessageContextMode) {
	now := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	dialogID, spaceID, studentID, teacherID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	course, lesson, path, item := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	dialogItem := teacherDialog(dialogID, spaceID, studentID, teacherID, lesson, now)
	dialogItem.TeacherContextType = domain.TeacherContextLesson
	dialogs := &fakeDialogs{item: dialogItem}
	messages := &fakeMessages{items: map[uuid.UUID]domain.Message{}}
	outbox := &fakeOutbox{}
	service := Service{Spaces: fakeSpaces{item: activeTestSpace(spaceID, studentID, now)}, Dialogs: dialogs,
		Members:  &fakeMembers{items: map[uuid.UUID]domain.Member{studentID: activeMember(dialogID, studentID, 0, 0, now)}},
		Messages: messages, Outbox: outbox, Tx: fakeTx{}, Now: func() time.Time { return now }, NewID: uuid.New}
	anchor := &domain.LessonMessageContext{Schema: domain.LessonMessageContextSchemaV2, Mode: domain.LessonMessageContextOverview,
		CourseID: &course, LessonID: &lesson, ContentRevision: uuid.NewString(), LearningPathID: &path, LearningPathItemID: &item, ContentDigest: "sha256:" + strings.Repeat("a", 64)}
	anchor.Mode = mode
	if mode == domain.LessonMessageContextSelection {
		selected := " \nExact frozen 界 selection\n "
		anchor.SelectedText = &selected
	}
	actor := domain.Actor{UserID: studentID, Role: "STUDENT"}
	typedAnchor := &domain.TeacherContentAnchor{
		Schema: domain.TeacherContentAnchorSchema, Kind: "LESSON", CourseID: course.String(),
		LessonID: lesson.String(), ContentRevision: anchor.ContentRevision, ContentDigest: anchor.ContentDigest,
	}
	input := CreateInput{ContentAnchor: typedAnchor, DialogID: dialogID, Body: "Explain frozen lesson", IdempotencyKey: uuid.New(), LessonContext: anchor}
	foreign := *anchor
	foreignLesson := uuid.New()
	foreign.LessonID = &foreignLesson
	invalid := input
	invalid.LessonContext = &foreign
	if _, err := service.Create(context.Background(), actor, invalid); !errors.Is(err, domain.ErrValidation) || len(outbox.items) != 0 {
		t.Fatalf("foreign lesson produced effect: %v", err)
	}
	created, err := service.Create(context.Background(), actor, input)
	if err != nil {
		t.Fatal(err)
	}
	if !domain.LessonMessageContextsEqual(created.View.Message.LessonContext, anchor) || !domain.TeacherContentAnchorsEqual(created.View.Message.ContentAnchor, typedAnchor) {
		t.Fatal("source anchor changed")
	}
	replay, err := service.Create(context.Background(), actor, input)
	if err != nil || replay.Created || replay.View.Message.ID != created.View.Message.ID || len(outbox.items) != 2 {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	for name, mutate := range map[string]func(*domain.LessonMessageContext){
		"path":     func(c *domain.LessonMessageContext) { id := uuid.New(); c.LearningPathID = &id },
		"item":     func(c *domain.LessonMessageContext) { id := uuid.New(); c.LearningPathItemID = &id },
		"digest":   func(c *domain.LessonMessageContext) { c.ContentDigest = "sha256:" + strings.Repeat("b", 64) },
		"revision": func(c *domain.LessonMessageContext) { c.ContentRevision = uuid.NewString() },
		"course":   func(c *domain.LessonMessageContext) { id := uuid.New(); c.CourseID = &id },
	} {
		t.Run(name, func(t *testing.T) {
			changed := *anchor
			mutate(&changed)
			retry := input
			retry.LessonContext = &changed
			if _, err := service.Create(context.Background(), actor, retry); !errors.Is(err, domain.ErrIdempotencyConflict) {
				t.Fatalf("changed anchor replay: %v", err)
			}
			if len(outbox.items) != 2 {
				t.Fatal("conflict created event")
			}
		})
	}
	changedAnchor := *typedAnchor
	changedAnchor.ContentDigest = "sha256:" + strings.Repeat("b", 64)
	changed := input
	changed.ContentAnchor = &changedAnchor
	if _, err := service.Create(context.Background(), actor, changed); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("changed typed anchor replay: %v", err)
	}
	messages.windowItems = []domain.Message{created.View.Message}
	request, err := service.GetTeacherRequestContext(context.Background(), dialogID, teacherID, created.View.Message.ID, 0)
	if err != nil || !domain.LessonMessageContextsEqual(request.Source.LessonContext, anchor) || !domain.TeacherContentAnchorsEqual(request.Source.ContentAnchor, typedAnchor) {
		t.Fatalf("private context lost anchor: %v", err)
	}
	for _, event := range outbox.items {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		if event.Subject == domain.EventDialogMessageCreated {
			var projected domain.LessonMessageContext
			if err := json.Unmarshal(payload["lesson_context"], &projected); err != nil || !domain.LessonMessageContextsEqual(&projected, anchor) {
				t.Fatalf("lifecycle projection lost anchor: %v", err)
			}
		}
		if event.Subject == domain.EventDialogTeacherRequested {
			if _, ok := payload["lesson_context"]; ok {
				t.Fatal("teacher trigger leaked anchor")
			}
		}
	}
	dialogs.item.TeacherContextType = domain.TeacherContextGeneralTeacher
	dialogs.item.ContextID = nil
	fresh := input
	fresh.IdempotencyKey = uuid.New()
	if _, err := service.Create(context.Background(), actor, fresh); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("v2 accepted outside lesson context: %v", err)
	}
}

func TestSALStandaloneLessonRetainsPinnedContentAnchor(t *testing.T) {
	for _, kind := range []string{"LESSON", "EXAMPLE", "TEST"} {
		t.Run(kind, func(t *testing.T) {
			now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
			dialogID, spaceID, studentID, teacherID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			lessonID := uuid.New()
			d := teacherDialog(dialogID, spaceID, studentID, teacherID, lessonID, now)
			d.TeacherContextType = domain.TeacherContextLesson
			messages := &fakeMessages{items: map[uuid.UUID]domain.Message{}}
			outbox := &fakeOutbox{}
			service := Service{Spaces: fakeSpaces{item: activeTestSpace(spaceID, studentID, now)}, Dialogs: &fakeDialogs{item: d},
				Members: &fakeMembers{items: map[uuid.UUID]domain.Member{studentID: activeMember(dialogID, studentID, 0, 0, now)}},
				Messages: messages, Outbox: outbox, Tx: fakeTx{}, Now: func() time.Time { return now }, NewID: uuid.New}
			wire, _ := json.Marshal(map[string]string{"schema": domain.LessonMessageContextSchemaV2, "mode": "lesson_overview", "course_id": "", "lesson_id": lessonID.String(), "content_revision": uuid.NewString(), "learning_path_id": uuid.NewString(), "learning_path_item_id": uuid.NewString(), "content_digest": "sha256:" + strings.Repeat("a", 64)})
			var lesson domain.LessonMessageContext
			if err := json.Unmarshal(wire, &lesson); err != nil {
				t.Fatal(err)
			}
			anchor := &domain.TeacherContentAnchor{Schema: domain.TeacherContentAnchorSchema, Kind: kind, LessonID: lessonID.String(), ContentRevision: lesson.ContentRevision, ContentDigest: lesson.ContentDigest}
			if kind != "LESSON" {
				anchor.ArtifactID = uuid.NewString()
				anchor.LanguageCode = "en"
				anchor.ContentDigest = "sha256:" + strings.Repeat("b", 64)
			}
			if kind == "TEST" {
				anchor.TaskID = uuid.NewString()
			}
			actor := domain.Actor{UserID: studentID, Role: "STUDENT"}
			input := CreateInput{ContentAnchor: anchor, DialogID: dialogID, Body: "Explain frozen content", IdempotencyKey: uuid.New(), LessonContext: &lesson}
			created, err := service.Create(context.Background(), actor, input)
			if err != nil || !domain.TeacherContentAnchorsEqual(created.View.Message.ContentAnchor, anchor) {
				t.Fatalf("standalone content pin not retained: %v", err)
			}
			replay, err := service.Create(context.Background(), actor, input)
			if err != nil || replay.Created || replay.View.Message.ID != created.View.Message.ID || len(outbox.items) != 2 {
				t.Fatalf("standalone replay produced another effect: %v", err)
			}
			messages.windowItems = []domain.Message{created.View.Message}
			request, err := service.GetTeacherRequestContext(context.Background(), dialogID, teacherID, created.View.Message.ID, 0)
			if err != nil || !domain.TeacherContentAnchorsEqual(request.Source.ContentAnchor, anchor) {
				t.Fatalf("standalone pin lost on Teacher projection: %v", err)
			}
		})
	}
}
