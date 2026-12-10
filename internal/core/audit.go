package core

import (
	"context"

	"github.com/programmism/brainiac/internal/store"
)

// audit records an operation in the append-only audit log. Best-effort: an
// audit failure is swallowed so it never fails the operation it records. The
// principal is the caller's name, or "operator" for an unscoped (Layer 1) call.
func (c *Core) audit(ctx context.Context, operation, target, namespace string) {
	if c == nil || c.pool == nil {
		return
	}
	who := "operator"
	if p := PrincipalFrom(ctx); p != nil {
		who = p.Name
	}
	_ = store.InsertAuditEntry(ctx, c.pool, store.AuditEntry{
		Principal: who, Operation: operation, Target: target, Namespace: namespace,
	})
}

// AuditToolRead records an explicit MCP read without copying any part of the
// request or response into the audit log.
func (c *Core) AuditToolRead(ctx context.Context, operation string) {
	c.audit(ctx, operation, "", "")
}

// auditScopedWrite uses the effective project after a write has been pinned.
func (c *Core) auditScopedWrite(ctx context.Context, operation, target, project string) {
	if p := PrincipalFrom(ctx); p != nil {
		project = p.Write
	}
	c.audit(ctx, operation, target, project)
}

// AuditLog returns the most recent audit entries (operator/read surface, #267).
func (c *Core) AuditLog(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	return store.RecentAuditEntries(ctx, c.pool, limit)
}
