# Architecture & Database Topologies (`kenya-notify`)

`kenya-notify` separates orchestration (`notify.NotifyHub`, `engine.Engine`) from persistence (`store.Store`) and transports (`provider.Provider`).

## Database Deployment Topologies
1. **Shared Host DB (`SharedSQLDB` + `TablePrefix: "kn_"`)**: Shares your existing PostgreSQL, MySQL, or SQLite `*sql.DB` alongside host tables (`patients`, `orders`, `caregivers`) without touching or closing your pool.
2. **Dedicated Notify DB (`Dialect` + `DSN`)**: Isolates notifications, templates, webhooks, opt-outs, and audit entries in its own SQL database or PostgreSQL schema (`SchemaName`).
3. **Hybrid Split Audit DB (`AuditDBDialect` + `AuditDBDSN`)**: Stores operational traffic in Primary DB and isolates immutable SHA-256 `audit_audit_log` rows into an audit DB via `store.SplitStore`.
4. **NoSQL (`store/nosql`)**: Implement `nosql.CollectionStore` for MongoDB/Redis/DynamoDB or use `nosql.NewMemoryStore()`.
