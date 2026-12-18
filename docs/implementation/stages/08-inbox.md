# 08 · Persistent inbox and read state

[All stages](../README.md) · [Previous](07-worker.md) · [Next](09-push.md)

**Goal** — Let a signed-in user browse and update a persistent inbox as soon as the API commits. This stage relies on the verified user principal, notification table and acceptance transaction from stages 02, 04 and 05. A provider outage must leave the inbox usable.

## HTTP contract

All paths below use `/api/v1/notifications` as the base. Every route requires a user JWT. Derive ownership from the verified subject only. Return private responses with `Cache-Control: no-store`.

| Request | Proposed result |
| --- | --- |
| `GET` with optional `limit`, `cursor` and `unread_only` | 200 with `items` and nullable `next_cursor` |
| `GET /unread-count` | 200 with integer `unread_count` |
| `PATCH /{id}/read` | 200 with the item ID and the original `read_at` timestamp |
| `PATCH /read-all` | 200 with `updated_count` and the applied cutoff |

One list response might look like this.

```json
{
  "items": [{
    "id": "6c173703-10bf-47ed-87f1-334ecbaf31bd",
    "type": "okr.assigned",
    "subject": "You have a new objective",
    "body": "Review the quarterly retention objective.",
    "metadata": {"objective_id": "obj-17"},
    "created_at": "2026-12-18T10:00:00Z",
    "read_at": null
  }],
  "next_cursor": null
}
```

Expose only approved user-facing metadata. Keep email addresses, delivery attempts, provider references and internal routing information private. Read state is independent of email opens and push delivery.

## Implementation sequence and files

1. `internal/transport/http/inbox.go` validates query parameters, UUIDs and optional read-all cutoff. Return 400 for an invalid cursor, timestamp or ID. Apply a default page size of 20 and a maximum of 100.
2. `internal/notification/application/inbox.go` takes the verified owner and a bounded query. Pass the owner explicitly to all repository methods. Reject user overrides, including query fields like `recipient_id`.
3. `internal/postgres/inbox.go` filters by recipient and orders newest first by `created_at` and `id`. Fetch one extra row to detect the next page. Encode the last returned pair in an opaque, integrity-protected cursor bound to the owner and filter. Never rely on the cursor alone for ownership.
4. Count unread rows with the owner’s partial index. Read from the primary for read-after-write consistency. The count and list can reflect different instants when updates race.
5. Mark one item read only when `read_at` is null. If already read, return its original timestamp. Return the same 404 for missing and foreign items.
6. Mark all currently visible unread rows for the verified owner up to an explicit cutoff in one bounded operation. Propose requiring the client to reuse the cutoff on retries. Reject future cutoffs. Preserve existing read times and keep newer notifications unread.

## Scale and failure behavior

Avoid deep offsets and a separate count query on every page. Measure large inboxes and the cost of marking many rows. If write durations exceed the request budget, design a separate resumable bulk operation with explicit completion semantics before changing this endpoint. Use a database timeout and return a retryable 503 on unavailable storage. Partial writes must roll back.

## Acceptance checks

- [ ] User A cannot list, count or mutate user B’s entries, including through a copied cursor or guessed UUID.
- [ ] Equal timestamps, intervening inserts and the final empty page do not duplicate results in a stable data set. New items appear on refresh.
- [ ] Concurrent read operations preserve the first read time. A retry of read-all with the original cutoff leaves newer rows alone.
- [ ] Verify unread-only filtering, empty inbox, counts before and after mutations, invalid inputs and provider downtime.
- [ ] Inspect list, count and mark-all plans for a heavily used account and confirm no provider data leaks.

## Decisions for review

Confirm metadata visibility, read-all cutoff format and inbox retention. Decide whether a read-all action covers every visible item or just the active filter. This plan assumes every item up to the cutoff.

**Next stage** [09 · OneSignal push notifications](09-push.md)
