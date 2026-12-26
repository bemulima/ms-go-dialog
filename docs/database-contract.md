# Database contract

PostgreSQL is owned exclusively by `ms-go-dialog`. Migrations are ordered reversible `.up.sql`/`.down.sql` pairs and do not use cross-service foreign keys.

Applied migrations are immutable. The initial group shape requires at least two members; migration `003_group_single_owner` explicitly permits one remaining member so an active owner can remain after others leave.

`scripts/migrate.sh` records applied versions in `dialog_schema_migration` and wraps each new migration plus its ledger insert in one transaction. Its bootstrap checks recognize databases created before the ledger was introduced, including whether the singleton-group constraint is already active.

## Tables

- `dialog_space`: integration key, Origin allowlist, personal/group and content policies.
- `dialog`: type, lifecycle, personal pair hash, optional teacher binding (`student_id`, `personal_teacher_id`, `teacher_context_type`, `context_id`), counters, message/event high-water marks, last activity.
- `dialog_member`: role, lifecycle, history boundary, independent read cursor/unread count, mute/archive state.
- `dialog_message`: mutually exclusive user/PersonalTeacher author, `web|telegram` channel, optional LearningAction, optional immutable legacy or `lesson-message-context.v1` JSON anchor, optional opaque PersonalTeacher `assistant_ui` JSONB envelope, same-dialog reply, content, immutable message order, latest event sequence, version and tombstone.
- `dialog_attachment`: service authorization and lifecycle metadata while FileStorage owns bytes.
- `dialog_outbox`: versioned lifecycle payload, finite claim lease, retries and publication evidence.
- `dialog_ws_ticket`: SHA-256 ticket hash, user/space binding and short expiry.
- `dialog_user_block`: directed user block relationship.

## Transaction boundaries

- Personal dialog and both memberships commit together.
- Group and initial membership set commit together.
- Message, dialog counters/sequences, recipient unread increments, attachment binding, and outbox insert commit together.
- A student teacher-dialog message also inserts `dialog.teacher.requested` in that same transaction. It shares the source mutation's event sequence with `dialog.message.created`; outbox uniqueness therefore includes subject.
- Updating or deleting an active student message in an active teacher dialog also inserts body-free `dialog.teacher.context-mutated` in the same transaction. It shares the ordinary lifecycle mutation's event sequence and cannot commit independently.
- An internally appended PersonalTeacher response or general-dialog proactive offer, dialog counters, student unread increment, and `dialog.message.created` evidence commit together.
- Read cursor, unread decrement, event sequence, and outbox insert commit together for one member only.
- Attachment ready/failed transitions and their message/dialog event evidence commit together after idempotent FileStorage work for active messages. Hidden messages finish the attachment transition without public event evidence; a later moderation restore carries the authoritative attachment snapshot.
- Migration `010_teacher_turn_ordering_v2` adds only the private Dialog high-water `max_teacher_turn_sequence` and nullable `dialog_message.teacher_turn_sequence`; it does not backfill historical rows. Migration `011_canonical_student_turn` adds a private receipt ledger with receipt/command/source evidence, canonical message link, correlation/causation, and a unique source action. It never stores body, browser value, Student state, or assistant UI. Its down migration fails closed once receipt evidence exists. With both rollout gates enabled, the receipt row, normal reply message, dense sequence/high-water, lifecycle evidence, and one body-free V2 Teacher trigger commit atomically.

Attachment activation and deletion batches are claimed atomically with `FOR UPDATE SKIP LOCKED` by moving the corresponding next-attempt timestamp to a finite lease deadline. This permits multiple worker replicas without concurrent normal processing; an abandoned claim becomes eligible again after the lease.

## Sequence distinction

`dialog.max_message_sequence` increments only for message creation. `dialog.max_event_sequence` increments for every durable change. `dialog_message.message_sequence` never changes; `last_event_sequence` advances on edits, deletes, moderation, or attachment projection changes.

`teacher_turn_sequence` is a dense per-dialog private Teacher-request order assigned by Dialog, not inferred from `message_sequence`, `event_sequence`, timestamps, NATS order, WebSocket order, or frontend order. It is nullable for legacy rows and all non-source messages. The partial unique index prevents duplicate non-null turns per dialog; checks require a non-negative high-water and a positive user-authored stored turn. It is not in public REST/WS or ordinary lifecycle projections.

Migration `004_teacher_dialogs` is additive and preserves existing personal/group rows. Its down migration fails closed while teacher-dialog, teacher-message, LearningAction, or teacher-request data exists instead of silently deleting it.

Migration `005_lesson_message_context` adds the optional JSON anchor with a
database constraint that limits it to user-authored rows with a revision string
and non-blank bounded selection. Message deletion clears the anchor. Its down
migration fails closed while any anchored row exists, so rollback cannot
silently erase selected-text provenance.

Migration `006_message_channel` backfills `web` and adds the bounded channel.
Its down migration fails closed while any non-web message exists.

Migration `007_assistant_ui` adds nullable JSONB without rewriting existing
messages. Its constraint limits the value to a non-deleted PersonalTeacher
message with the exact `assistant-ui.v1` root shape and no more than 32 blocks;
the application additionally enforces object blocks and a 65,536-byte encoded
cap while leaving block semantics opaque. Its down migration fails closed while
any structured message exists.

Migration `008_lesson_message_context_v1` widens the existing JSONB constraint
to an exact legacy-or-v1 union without rewriting rows. V1 stores exact schema,
mode, Course/lesson UUID strings, RFC3339Nano revision, and mode-dependent
selection; application validation binds the lesson UUID to the dialog context
and enforces the revision parser and Unicode count. Update SQL never replaces
the anchor, while delete clears it. The down migration fails closed while any
v1 anchor exists, then restores the legacy-only constraint.

Migration `009_teacher_context_contracts` additively allowlists the body-free
`dialog.teacher.context-mutated` outbox subject. No table or message row shape
changes. Its down migration fails closed while such events remain.

Migration `010_teacher_turn_ordering_v2` is additive and intentionally leaves
all existing messages unsequenced. Its down migration fails closed when any
high-water is non-zero, any stored turn exists, or a V2 Teacher request outbox
row exists; it never deletes or invents historical order.

Migration `012_lesson_message_context_v2` widens only the existing JSONB
constraint, preserving the legacy and V1 branches. V2 requires exact non-zero
Course/lesson/revision/path/item UUID strings, lowercase SHA-256 digest, and
mode-dependent selection of at most 12,000 Unicode code points. It rejects
missing, null, unknown, and cross-mode fields; it adds no column or table.
Application validation binds the lesson UUID; Teacher verifies the complete
anchor against Student's authoritative frozen assignment. Its down migration
uses an explicit transaction and exclusive table lock, refuses while any V2
anchor exists, and restores the exact migration 008 constraint without deleting
or converting message data.

Migration `017_standalone_lesson_context` permits an explicitly empty
`course_id` for a standalone frozen V2 lesson. The Student path, occurrence,
lesson revision and digest remain mandatory. Dialog preserves the empty field
through persistence and replay. Teacher resolves the lesson and method from the
owning services. Rollback requires all retained messages to satisfy the earlier
constraint.

## Teacher policy source selection (015)

Migration 015 adds nullable immutable `dialog_message.teacher_policy_selection`, bound to an existing Student-authored Teacher message. Its up migration uses the existing script transaction; down locks and refuses retained data. The [selector contract](teacher-policy-selection-v1.md) records replay, deletion, and deployment semantics. Source SQL has not been executed.

Migration `016_teacher_content_anchor` adds nullable `dialog_message.content_anchor`.
The value belongs to student-authored Teacher source messages and participates
in idempotency comparison. Edits keep it and deletion clears it. Rollback locks
the table and refuses to discard existing anchors.

## Mentor MCP message receipts

Migration 016 adds `dialog_mentor_mcp_message_receipt`. The primary key is
`(mentor_id, request_id)`. It stores the immutable command digest and unique
reference to the committed message. The receipt and message commit together.
Updates, deletes, and truncation are denied. Rollback requires an empty receipt
table.

## Multiple general teacher chats

Apply migration `018_teacher_chats` transactionally before deploying Dialog. Existing rows retain their IDs and a null `teacher_chat_key`. The unique teacher context index and primary lookup cover only those rows. Upgrade all readers before allowing additional chats. Older lookup code can select the wrong conversation.

Additional general chats have separate IDs, memberships and turn counters. A unique request UUID within a space, student and teacher binding and the immutable original title digest protect retries across renames. `teacher_chat_title` supplies the display name. `teacher_chat_revision` guards metadata changes independently of message activity. Archive uses `dialog_member.archived_at` and hides the chat from the ordinary list while retaining direct history and chat management access.

Run the down migration in a transaction. It refuses to discard additional chats or metadata edits.

## Study transfer

Apply `019_study_transfer` transactionally after 018. Each target has at most one source, a pinned response, source metadata revision, event sequence and grant time. Foreign keys remove the link when a dialog is deleted. The down migration refuses retained grants. No message bodies or profile values are duplicated.

### TCI-13

Миграция 020 нужна до обновления Dialog. У обычных чатов оба флага по умолчанию выключены. Отключение переноса удаляет связанные разрешения в транзакции изменения ревизии чата. Откат заблокирован при наличии активных настроек приватности.
