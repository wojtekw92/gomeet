# Product Positioning

GoMeet is a private-beta booking app for operators who want a small, self-hosted scheduling system instead of another hosted scheduling SaaS.

## Core Promise

GoMeet helps a small operator publish booking links, collect appointment details, avoid obvious scheduling conflicts, and manage bookings from an admin workspace while keeping the application and SQLite data under their control.

The product is intentionally simple: one operator runs the service, configures workspaces and events, connects SMTP, imports external busy time from iCal URLs on a periodic worker, and confirms paid bookings manually.

## Who It Is For

- Consultants, tutors, clinics, studios, and service providers running a private booking flow.
- Small teams that can appoint an operator to manage users, events, payment confirmation, and calendar sync.
- Self-hosters who prefer clear operations, SQLite backups, SMTP email, and reverse-proxy deployment over a managed SaaS account.
- Paid bookings where manual confirmation is acceptable, such as bank transfer, invoice, cash, BLIK, or other offline settlement.

## Who It Is Not For Yet

- Buyers who need GoMeet hosted and operated for them.
- Teams that require Stripe checkout, automatic payment settlement, refunds, or subscription billing inside the product.
- Organizations that require OAuth calendar login, provider push notifications, or automatic two-way calendar writes.
- Sales teams that need automatic round-robin routing, pooled availability, lead assignment, or marketplace-style provider matching.
- Public self-serve signups where unknown users can create their own workspace without an operator.

## Intentional Beta Boundaries

Manual payments are not a placeholder for broken checkout. In private beta, they are the supported payment model: GoMeet holds the slot, shows operator-provided payment instructions, records the customer's reference, and waits for an authenticated admin to confirm the booking.

Calendar sources are operator-controlled, while enabled iCal feeds sync automatically on startup and at a configurable interval. GoMeet shows worker and source health in the admin UI, retains Sync now for immediate verification, and rejects unsupported recurrence rules rather than guessing. It does not promise OAuth calendar access, provider push notifications, or automatic calendar writes.

Public booking windows are capped at 365 days. Automatic and manual calendar imports cover the same one-year horizon so GoMeet does not offer public slots beyond its imported conflict coverage.

GoMeet assumes a self-hosted operator model. The operator is responsible for HTTPS, SMTP, backups, admin access, calendar source freshness, manual payment checks, and deciding when a beta deployment is ready for real invitees.
