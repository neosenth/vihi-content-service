# vihi-content-service

ConnectRPC service for ViHi posts and content lifecycle.

## Responsibilities

- content creation, updates, publishing, and location handling (`content.v1.ContentService`)
- content lifecycle events and notification views
- transactional outbox for reliable event publishing to NATS
- account-deletion worker for deleted users' content

## Stack

- Go, ConnectRPC (protobuf contracts from `vihi-proto-registry`)
- PostgreSQL with migrations, NATS event publishing via transactional outbox
- Deployed as part of the ViHi platform composition (see `vihi-platform`)

## Local Run

1. Copy env and fill secrets (see `env.example` conventions in sibling services)
2. Run migrations: `make migrate-up`
3. Start service: `make run`