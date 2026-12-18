# 10 · SMTP email

[All stages](../README.md) · [Previous](09-push.md) · [Next](11-recovery.md)

**Goal** — Submit one plain-text message to a configured SMTP relay for each requested email delivery. Requires the validated address from stage 05 and the worker outcome contract from stage 07.

## Message and trust contract

The trusted sending service supplies the address, subject and finished body. It is responsible for matching the address to the recipient and having permission to send. Restrict email creation to approved services. Each delivery has one envelope recipient. The notification service controls the sender, reply policy, relay host and credentials.

| Field | Proposed handling |
| --- | --- |
| Envelope recipient and `To` | Parse one mailbox. Reject extra addresses and CR/LF injection. |
| `From` | Fixed verified sender configured for the environment |
| `Subject` and body | Encode headers correctly and send UTF-8 plain text with MIME headers |
| `Message-ID` | Stable value derived from the delivery UUID and a controlled sender domain |
| `Date` | Persist the original message date for repeat submissions |

Never accept arbitrary relay URLs, attachment paths, additional headers, CC or BCC. Keep addresses and content out of queue payloads and logs.

## Files and implementation sequence

1. `internal/config/` validates host, port, TLS mode, sender, credentials and timeouts when email is enabled. Use a local mail sink for development and separate credentials for production.
2. `internal/delivery/smtp/message.go` builds a deterministic message from the stored notification and stable delivery identity. Test Unicode, newlines, dot-stuffing and size boundaries.
3. `internal/delivery/smtp/client.go` establishes authenticated transport with certificate verification and mandatory TLS in production. Apply connection, command and overall deadlines within the worker lease. Abort on TLS downgrade or authentication errors.
4. Submit the envelope, recipient and data. Capture the final reply after the message data and record the SMTP phase reached. Classify the result before closing the connection. A later failure during QUIT does not erase an observed acceptance.
5. `internal/notification/application/` passes the typed outcome to the same delivery transaction and ACK rules used by push. Record a safe reply category and provider reference when available.

## Handling uncertainty

| Observation | Action |
| --- | --- |
| Final success reply after message data | Mark relay acceptance. Mailbox delivery remains unknown. |
| Temporary 4xx reply or connection error before submission | Retry with backoff within the attempt budget |
| Permanent recipient rejection | Record terminal rejection for email alone |
| TLS, authentication or sender configuration failure | Pause email, alert and protect outstanding jobs |
| Disconnect after data or crash before persisting the final reply | Record uncertainty and apply the approved duplicate policy |

[SMTP timeout guidance in RFC 5321](https://www.rfc-editor.org/rfc/rfc5321#section-4.5.3.2) describes the duplicate risk. A stable Message-ID aids investigation but cannot guarantee deduplication. The animation favors delivery and retries uncertain submissions. For sensitive messages, an alternative is to hold ambiguous cases for manual review.

## Scale and acceptance checks

Start with bounded sends and no shared concurrent SMTP session. Respect relay quotas across replicas. Reuse healthy connections only after measuring handshake overhead. Set provider deadlines and defer retry waits to PostgreSQL so a slow relay cannot occupy the worker indefinitely.

- [ ] A local mail sink receives one message with the approved sender, exact recipient, stable Message-ID and correct Unicode text.
- [ ] Reject header injection, multiple recipients, untrusted certificates and missing credentials before transmitting sensitive data.
- [ ] Simulate 4xx, 5xx, lost final reply, post-acceptance disconnect and crash before commit. Check recorded outcomes and duplicate exposure.
- [ ] A failed email leaves any successful push and inbox entry intact. Verify redacted errors and bounded connection counts.

## Decisions for review

Choose the relay, sender domain, TLS mode, quota and duplicate policy before live traffic. Agree who handles bounces, suppression and sender-domain setup. Inbound bounce processing is outside the first release.

**Next stage** [11 · Retries, backoff and recovery](11-recovery.md)
