# HTTP contract

Route groups follow the platform convention:

- `/healthz`, `/readyz`, `/metrics`: private operational endpoints without actor authentication;
- `/api/v1`: authenticated user operations;
- `/admin/v1`: explicit role-protected administration and moderation;
- `/internal/v1`: exact service-purpose tokens; Mentor contact uses a separate credential from Teacher operations.

Bodies reject unknown fields and acting-user fields. Commands documented without a request body accept an absent/whitespace body or one empty `{}` object up to 1 KiB; additional JSON values, fields, and oversized bodies are rejected. Pagination cursors are opaque, base64url encoded, and bound to their dialog/direction.

## Mentor contact (private, disabled by default)

`POST /internal/v1/mentor-dialog/ensure-personal` is a private producer for
`ms-go-mentor`. The caller authenticates the Student and resolves the selected
published Offer to its current approved human Mentor. It must recheck that
selection after the response. The route is never exposed through a public
Gateway alias and never accepts a browser-declared role, actor or space.

It requires exactly one `X-Internal-Token` with the distinct
`DIALOG_MENTOR_INTERNAL_TOKEN`. `DIALOG_MENTOR_CONTACT_ENABLED` defaults to false;
`DIALOG_MENTOR_CONTACT_SPACE_KEY` selects an existing active space whose policy
allows personal dialogs. No space, table or migration is created by this feature.

Request (`application/json`, at most 1024 bytes, no query/Content-Encoding):

```json
{"schema":"mentor-contact.ensure.v1","student_id":"11111111-1111-4111-8111-111111111111","mentor_id":"22222222-2222-4222-8222-222222222222"}
```

All three strings are required. UUIDs are distinct, nonzero and canonical
lowercase. Unknown, duplicate (including escaped duplicate), null or nested
fields and trailing JSON are rejected before any business operation.

Create and idempotent pair replay both return `200` with `Cache-Control: no-store`:

```json
{"data":{"schema":"mentor-contact.dialog.v1","dialog_id":"33333333-3333-4333-8333-333333333333","dialog_version":1,"student_id":"11111111-1111-4111-8111-111111111111","mentor_id":"22222222-2222-4222-8222-222222222222"}}
```

`dialog_version` is a positive PostgreSQL integer, at most 2147483647. This
closed response contains no messages, member roster, learning data or grants.
One existing personal pair in the configured space is reused; selecting another
Offer from the same Mentor does not create another conversation or change an
assignment. The operation never sends a message.

The existing error envelope is `{error,message,request_id,details:null}`:
`400 invalid_request`, `401 authentication_required`, `403 user_blocked` or
`dialog_forbidden`, `404 space_not_found` or `dialog_not_found`,
`409 feature_disabled`, `422 participant_unavailable`, `429 rate_limited`
(`Retry-After: 1`), and `503 dependency_unavailable`. If no distinct purpose
credential is configured, the route is absent (`404`). Unexpected persistence
failures use the existing body-safe `500 internal_error` response.

Both participant accounts are resolved before and after provisioning. Current
local space and pair-block checks fence the transaction and exact active-pair
readback. A denial after commit suppresses the response; it does not delete
previously committed personal history. A same-pair retry safely resolves that
outcome. This is not a claim of atomic authorization across User/Mentor/Dialog.

## Operational API

`GET /healthz` is liveness only and returns `200` while the process can serve HTTP. `GET /readyz` returns `200` only when all dependencies required by the configured runtime mode are usable, otherwise `503`. It reports only `ok`/`failed` component states and never exposes connection strings or dependency error messages. `GET /metrics` returns Prometheus text format with route-template HTTP labels and no user, dialog, message, attachment, or request identifiers.

These routes are served on the private service port. The gateway must not expose them under `/api/dialog/v1`.

## User API

```http
PUT    /api/v1/dialog/personal/ensure
POST   /api/v1/dialog/group/create
GET    /api/v1/dialog/teacher-chats/{dialogID}
POST   /api/v1/dialog/teacher-chats/{dialogID}
PUT    /api/v1/dialog/teacher-chats/{dialogID}
GET    /api/v1/dialog/list
GET    /api/v1/dialog/get/{dialogID}
PUT    /api/v1/dialog/update/{dialogID}
PUT    /api/v1/dialog/read/{dialogID}
PUT    /api/v1/dialog/read-all/{dialogID}
POST   /api/v1/dialog/leave/{dialogID}
POST   /api/v1/dialog-member/add/{dialogID}
DELETE /api/v1/dialog-member/remove/{dialogID}/{userID}
PUT    /api/v1/dialog-member/role/{dialogID}/{userID}
PUT    /api/v1/user-block/{userID}
DELETE /api/v1/user-block/{userID}
GET    /api/v1/message/window
GET    /api/v1/message/list
GET    /api/v1/message/get/{messageID}
GET    /api/v1/message/changes
POST   /api/v1/message/create
PUT    /api/v1/message/update/{messageID}
DELETE /api/v1/message/delete/{messageID}
POST   /api/v1/message-attachment/upload
GET    /api/v1/message-attachment/signed-url/{attachmentID}
DELETE /api/v1/message-attachment/delete/{attachmentID}
POST   /api/v1/realtime/ticket
GET    /api/v1/ws
```

### Initial message window

`GET /message/window?dialog_id=<uuid>&before=10&after=20` returns ascending messages around the actor's first unread boundary, current per-member read state, and both dialog high-water marks. With no unread messages it spends the full `before + after` budget on the latest messages. `older_cursor` and `newer_cursor` are non-null only when at least one visible message exists in that direction.

### Read

`PUT /dialog/read/{dialogID}` accepts only `{"through_message_sequence": 123}`. The service updates the authenticated member with `GREATEST(current, requested)` and returns authoritative read state. `PUT /dialog/read-all/{dialogID}` accepts no body and atomically advances only that member to the current maximum message sequence.

### Teacher dialogs and message authors

Student chat management requires an owned `general_teacher` dialog. Dialog derives the space, student and teacher from that membership. The browser cannot supply a new binding.

- GET returns `items` including archived chats for that binding. Each record has `id`, `title`, `primary`, `archived` and `revision`.
- POST accepts a UUID `idempotency_key` and a title of 1–100 characters without surrounding whitespace or controls. Creation and retries return the chat (200). Reusing the key with a different original title returns 409.
- PUT targets the specified chat and requires its current `revision` and at least one of `title` or `archived`. Success returns 204. A stale revision returns 409. Archive preserves access to history.

Internally provisioned teacher dialogs appear in the ordinary list/get/history APIs because the real student is their only member. Their response includes `student_id`, `personal_teacher_id`, `context_type`, and optional `context_id`.

Message responses include `author_type` and `channel`. Existing user messages keep `sender_id`; PersonalTeacher messages return `sender_id: null` and `personal_teacher_id`. Browser-created messages use `web`; a teacher response inherits its source channel. `POST /message/create` accepts optional `learning_action_id`: it is required for student messages in `lesson_task`, `practice_task`, and `project` teacher dialogs and rejected everywhere else.

For a `lesson` teacher dialog, new `POST /message/create` producers send one of
the following strict `lesson-message-context.v1` anchors:

```json
{
  "lesson_context": {
    "schema": "lesson-message-context.v1",
    "mode": "lesson_overview",
    "course_id": "a72d65b0-38a2-41d6-b4e6-5a716a2e4b91",
    "lesson_id": "90aa3491-4c6a-46cb-8c8f-7e57db13fe8e",
    "content_revision": "2026-08-31T12:00:00.123Z"
  }
}
```

or:

```json
{
  "lesson_context": {
    "schema": "lesson-message-context.v1",
    "mode": "selection",
    "course_id": "a72d65b0-38a2-41d6-b4e6-5a716a2e4b91",
    "lesson_id": "90aa3491-4c6a-46cb-8c8f-7e57db13fe8e",
    "content_revision": "2026-08-31T12:00:00.123Z",
    "selected_text": "the exact text selected in the lesson"
  }
}
```

`course_id` and `lesson_id` are non-zero UUIDs, and `lesson_id` must match the
dialog's `context_id`. The revision must be RFC3339Nano. Overview mode forbids
even a null `selected_text`; selection mode requires exact non-blank text of at
most 12,000 Unicode code points. Unknown fields are rejected. Dialog preserves
selected text without trimming or reformatting. Create replay compares the
complete normalized anchor. `PUT /message/update/{messageID}` has no
`lesson_context` input and rejects one as unknown, so a body edit cannot replace
the anchor; delete clears it. Message get/list/window/changes and internal
Teacher request history return the stored anchor, while a tombstone omits it.
Every non-lesson context rejects this object. Dialog does not claim Course
ownership or content validity.

For compatibility, the legacy exact object
`{"content_revision":"...","selected_text":"..."}` remains readable,
replayable, and temporarily accepted. It receives no fabricated IDs or mode.
Deploy Dialog migration/application first, then the v1 lesson producer, and
only then deploy a Teacher consumer that requires v1 for newly created source
messages. Historical legacy rows remain supported.

PersonalTeacher-authored message responses may also include `assistant_ui`:

```json
{
  "schema": "assistant-ui.v1",
  "blocks": [{"type": "choice", "data": {}}]
}
```

Dialog validates only the exact root schema, JSON/object shape, at most 32
blocks, and at most 65,536 encoded JSON bytes. Block discriminators and data are
opaque. `body` remains present as the mandatory plain-text fallback. Browser
`POST /message/create` and `PUT /message/update/{messageID}` reject
`assistant_ui` as an unknown field.

S0/S2 reserve no public canonical-action message input. Browser
`POST /message/create` continues to reject `interaction`, `action_receipt_id`,
`correlation_id`, `causation_id`, `teacher_turn_sequence`, source prompt
identity/version, `source_ui_digest`, `block_id`, and `action_id` as unknown
fields. Private ordering V2 and the receipt ledger have no public response
field. Browsers call Teacher's action command only and never dual-write a
Teacher action plus a Dialog message.

## Admin API

```http
POST /admin/v1/space/create
GET  /admin/v1/space/list
PUT  /admin/v1/space/update/{spaceID}
GET  /admin/v1/dialog/list
PUT  /admin/v1/dialog/close/{dialogID}
PUT  /admin/v1/dialog/reopen/{dialogID}
PUT  /admin/v1/message/hide/{messageID}
PUT  /admin/v1/message/restore/{messageID}
```

Administrative dialog listing does not expose message bodies or anchors. The
existing role-protected hide/restore command for an exact message ID returns the
same message projection, so an anchored target includes `lesson_context`; its
moderation event does likewise. This does not create a separate lesson lookup
or broaden the moderation authorization boundary.

## Internal API

The internal contour requires an exact `X-Internal-Token` and is never exposed through the gateway.

```http
PUT  /internal/v1/teacher-dialog/ensure
GET  /internal/v1/teacher-dialog/{dialogID}/request/{sourceMessageID}?personal_teacher_id=<uuid>&before=20
POST /internal/v1/teacher-dialog/{dialogID}/message
POST /internal/v1/teacher-dialog/{dialogID}/proactive-message
POST /internal/v1/teacher-dialog/{dialogID}/student-channel-message
POST /internal/v1/teacher-dialog/{dialogID}/assistant-ui-source
POST /internal/v1/teacher-dialog/{dialogID}/canonical-student-turn
```

Ensure accepts `space_key`, `student_id`, `personal_teacher_id`, `context_type`, and optional `context_id`; it is idempotent for that binding.

Proactive append accepts `personal_teacher_id`, UUID `idempotency_key`,
mandatory `body`, and optional bounded `assistant_ui`. It is valid only for the bound active `general_teacher` dialog and
returns `201` for the first commit or `200` for an identical replay. The
created message has no user source, reply, LearningAction, or lesson context.

The request query returns the exact active student source message and no more than 49 preceding visible messages. It verifies the requested PersonalTeacher binding and never returns unrestricted history. For `lesson`, the source includes its revision/selection anchor so Teacher can verify it against Course; the integration event remains body- and context-free.

Student-channel append accepts the bound `student_id`, `personal_teacher_id`, a
UUID `idempotency_key`, literal `telegram` channel, and body. It is restricted
to the active `general_teacher` dialog and returns the ordinary message
contract. It accepts no sender override, attachments, reply, LearningAction, or
lesson context.

Append accepts `personal_teacher_id`, `source_message_id`, `idempotency_key`, mandatory `body`, and optional bounded `assistant_ui`. It accepts no sender, targets, mastery, attachments, or LearningAction override. The response is authored by the bound PersonalTeacher, replies to the source, copies its LearningAction reference, and is idempotent per PersonalTeacher and key across the normalized complete `body + assistant_ui` representation.

Stored-block source lookup accepts the exact body
`{"student_id":"<uuid>","personal_teacher_id":"<uuid>","message_id":"<uuid>"}`
of at most 4,096 bytes. For an active bound teacher dialog and its active
PersonalTeacher-authored message with non-empty stored structured UI, it returns
the exact `dialog-assistant-ui-source.v1` object: `schema`, binding
`dialog_id`/`student_id`/`personal_teacher_id`/`context_type` and optional
`context_id`, `message_id`, immutable `message_sequence`, current
`message_version`, and canonical `assistant_ui`. It never returns message body,
links, attachments, lesson context, or LearningAction. Wrong, absent, inactive,
or cross-binding targets all return the same `404 message_not_found`. Malformed,
unknown-field, and oversized requests return `400`. Dialog validates only the
existing `assistant-ui.v1` root envelope; Teacher owns block semantics and ID
resolution. This endpoint exists only under the exact-token internal router.

Canonical materialization has one strict nested request contract (the standard
1 MiB JSON request ceiling; unknown fields are rejected):

```json
{
  "identity": {
    "schema": "canonical-student-turn-identity.v1",
    "dialog_id": "<route UUID>",
    "student_id": "<uuid>",
    "personal_teacher_id": "<uuid>",
    "action_receipt_id": "<uuid>",
    "correlation_id": "<same receipt UUID>",
    "causation_id": "<same receipt UUID>",
    "canonical_message_command_id": "<uuid>",
    "interaction": {"schema":"canonical-student-turn-interaction.v1", "kind":"teacher_action_receipt", "action_receipt_id":"<same receipt UUID>", "source_prompt_message_id":"<uuid>", "source_prompt_message_version":1, "block_id":"opaque-id", "action_id":"opaque-id", "source_ui_digest":"<64 lowercase hex>"}
  },
  "canonical_body": "server-derived normal Student text"
}
```

It is exact-token internal-only, defaults disabled through
`DIALOG_CANONICAL_STUDENT_TURN_ENABLED`, and requires ordering V2. It verifies
the active `general_teacher` binding, exact PersonalTeacher source/version and
stored UI digest, and normal content policy. First commit returns `201` and an
ordinary existing message response; exact replay returns `200` and the same
response. The response contains no receipt, interaction, digest, command ID,
or private sequence. Reusing receipt, command, source action, body, or metadata
inconsistently returns `409`; exact committed replay remains available when the
runtime flags are later disabled.

## Explicit Teacher policy selection

The existing message Create command and Message DTO accept/echo the optional closed `teacher_policy_selection` union. See [the owned selector contract](teacher-policy-selection-v1.md) for supported Teacher contexts, default-off admission, immutable source intent, same-key recovery, and current Mentor proof in the companion Teacher consumer. No new route or user grant is introduced.

### Standalone frozen lesson content anchors

For an explicitly standalone `lesson-message-context.v2` (`course_id` is the empty string), the accompanying `teacher-content-anchor.v1` may omit `course_id` for LESSON, EXAMPLE or TEST. It must not invent a module, must carry the same lesson UUID and frozen revision UUID, and must carry a valid digest. LESSON must match the lesson digest; EXAMPLE and TEST retain their own artifact digest and are permitted only in overview mode. This is a Dialog reference binding, not a grant to read an artifact. Teacher and the content owner still verify entitlement and exact immutable publication before use; existing course-backed artifact reads must not be used as a fallback for unsupported standalone artifacts. The no-course form is not valid in lesson-task dialogs or legacy lesson contexts.

## Explicit study continuation

GET teacher-chats may include `continuation_prompt` for the latest eligible teacher response. To opt in, POST to the source ID with that UUID, title and idempotency key. A stale selection conflicts. The source and response are included in the creation digest. Omitting the field creates an independent chat.

After checking both memberships, active general dialogs, space, student, teacher, history access and pinned source versions, private Teacher request context may include `study_transfer` with `source_dialog_id` and `prompt_id`. This authorizes only a scoped lookup. Teacher determines whether a compatible summary exists.

### TCI-13 · Чаты преподавателя

POST teacher-chats принимает temporary. Временный чат сохраняет историю, несовместим с continuation_prompt и всегда имеет transfer_off. PUT с revision и transfer_off отключает перенос в обе стороны для конкретного чата. Повторное включение требует нового выбора источника. Список возвращает temporary, transfer_off и при действующей связи source_dialog_id. Приватный контекст Teacher передаёт temporary для временного чата.

### TCI-14

GET /internal/v1/teacher-dialog/{dialogID}/study-access?student_id=<uuid> требует внутренний токен. Только 204 подтверждает право читать структурированную память активного общего чата. Временный и архивный чаты исключены. Отключение переноса не запрещает локальную память.

PUT teacher-chats с revision и remove=true скрывает дополнительный чат, отзывает обе стороны связей и сохраняет историю на сервере. Основной чат защищён. Архивирование обратимо. Учебные данные Student и Calendar остаются без изменений.
