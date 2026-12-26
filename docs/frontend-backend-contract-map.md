# Frontend/backend contract map

## Loading and unread algorithm

1. Open a dialog with `GET /api/v1/message/window?dialog_id=<uuid>&before=10&after=20`. The backend anchors the ascending window at the first unread incoming message; when there is no unread message it uses the full `before + after` budget for the newest window.
2. Treat returned `read_state` as authoritative. Merely downloading a message never marks it read.
3. Render messages in ascending `message_sequence`: already-read history is above the unread boundary and unread messages are below it.
4. Observe incoming message elements with `IntersectionObserver`. After a message is materially visible (recommended threshold `0.6` for `150–250 ms`), advance a local contiguous high-water mark. Own, deleted, or hidden sequence positions may be crossed but do not contribute to `unread_count`.
5. Debounce/batch the highest contiguous value into `PUT /api/v1/dialog/read/{dialogID}` with `{"through_message_sequence":N}`. Never send one request per row. Apply the returned read state; an optimistic badge decrement is allowed but must be reconciled to the response. Requests may finish out of order: the backend treats a cursor at or below the stored cursor as a successful no-op and always returns authoritative state.
6. When the user scrolls near the newer edge, request `GET /message/list` with `after_cursor`. Continue while a newer cursor exists. Older history uses `before_cursor` and never changes read state by itself.
7. The “down/read all” action calls `PUT /api/v1/dialog/read-all/{dialogID}`. The transaction snapshots the current dialog maximum, changes only the actor's `dialog_member` row, returns `unread_count=0`, and emits `read.updated` for the actor's other sessions.

For a loaded window of 20 rows, rows already above the server read boundary remain read; only newly visible contiguous incoming rows advance the boundary. The client must not infer “20 loaded means 20 read.” This keeps reloads, multiple devices, edits, deletions, and reconnects deterministic.

## Realtime reconciliation

One WebSocket covers one user and one space, not one dialog. `connection.ready.dialogs` maps every active dialog ID to its current `max_event_sequence`. Compare those values with local cursors, reload the dialog snapshot, then request `/message/changes?after_event_sequence=...` for message gaps. Deduplicate every durable frame by `event_id`.

If a new message arrives while the user is at the bottom and it becomes visible, run the same batched read-through algorithm. Otherwise keep it below the viewport and increment the badge from the durable event/snapshot. Membership removal is delivered once and then the local subscription is revoked.

## UI actions to backend contracts

Student home uses `GET` and `POST /dialog/teacher-chats/{dialogID}` for discovery and creation. Rename, archive and restore use `PUT` on the target with its metadata revision. Selecting a chat scopes history, sends and replies to that dialog ID.

| UI action | REST command/query | Realtime evidence |
| --- | --- | --- |
| Open or create personal chat | `PUT /dialog/personal/ensure` | `dialog.created` |
| Open an already provisioned PersonalTeacher chat | ordinary dialog list/get | `dialog.created` and normal high-water marks |
| Create group | `POST /dialog/group/create` | `dialog.created` |
| Rename/manage group | `PUT /dialog/update`, member routes | `dialog.updated`, `member.*` |
| Initial messages | `GET /message/window` | `connection.ready` high-water marks |
| Older/newer page | `GET /message/list` | none required |
| Send/edit/delete | message command routes | `message.created/updated/deleted` |
| Ask Teacher in task/project context | message create with required `learning_action_id` | source `message.created`, later response `message.created` |
| Ask Teacher about a lesson | message create with `lesson-message-context.v1`; `lesson_overview` has no selection, `selection` carries exact non-empty text | source `message.created` includes the anchor, later response is another `message.created`; stale/mismatched content fails closed in Teacher |
| Reply | `reply_to_message_id` on create | message payload contains reference |
| Upload image/file | attachment upload, then ID on message create | `attachment.ready/failed` |
| Render attachment | attachment signed-url route | ready status |
| Scroll-read | `PUT /dialog/read/{dialogID}` | `read.updated` |
| Read all/down button | `PUT /dialog/read-all/{dialogID}` | `read.updated` |
| Typing | WebSocket `typing.start/stop` with `dialog_id` | ephemeral `typing.started/stopped` |

Teacher messages are not synthetic user messages. Render by `author_type`: `user` uses `sender_id`; `personal_teacher` uses `personal_teacher_id` and has `sender_id: null`. `channel` is provenance (`web` or `telegram`), not a separate thread; all messages remain in the same ordered history. The browser cannot submit a PersonalTeacher author, select a channel, or call an internal append route.

A PersonalTeacher message may include an optional opaque `assistant_ui` with
schema `assistant-ui.v1`. Consumers independently validate supported block
discriminators and drop unsupported/malformed blocks, while always rendering
the mandatory escaped `body` fallback. Browser message create/update cannot
write the field.

New lesson producers send the exact v1 schema with Course/lesson UUIDs and the
Course revision. Never add `selected_text` in overview mode; never trim or
rebuild the selection in selection mode. Treat the returned anchor as immutable
message evidence. Legacy revision/selection objects remain renderable during
rollout but must not be upgraded client-side by inventing IDs.

## Canonical Teacher action flow and S1 ordering

S2 adds no browser Dialog write. A browser sends one action command to Teacher
only; it never posts a companion
message to Dialog and cannot submit `interaction`, `action_receipt_id`,
`correlation_id`, `causation_id`, `teacher_turn_sequence`, source prompt
identity/version, or `source_ui_digest` to Dialog. `block_id` and `action_id`
belong only to the Teacher action command, never to a browser Dialog message.
Teacher validates the stored assistant-UI source and materializes one ordinary
Student message through an internal Dialog command. REST and WebSocket
`message.created` remain reconciliation evidence for that message and the
eventual response; neither is permission to execute the action or proof of
causal ordering.

S1 changes no browser route or message shape. Its default-disabled
`DIALOG_TEACHER_ORDERING_V2_ENABLED` flag makes Dialog allocate a private dense
Teacher turn only for a committed Student source and emit one V2 integration
trigger. The value is absent from REST, WebSocket, and normal lifecycle
messages; it cannot be supplied by a browser. Enabling the flag requires a
uniform producer rollout after Teacher accepts V2 and completes its legacy
cutover barrier.

The separate default-disabled `DIALOG_CANONICAL_STUDENT_TURN_ENABLED` gate
requires S1 V2. Its exact-token nested materialization command atomically
stores private receipt evidence, the normal reply turn, and one V2 trigger.
REST/WS message delivery remains reconciliation evidence; receipt, UI digest,
opaque action IDs, command ID, and private dense turn sequence never reach a
browser projection.
