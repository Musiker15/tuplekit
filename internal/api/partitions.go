// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// getPartitions shows how a table is partitioned: its key, the table it is
// a partition of and its partitions. Partitions and parents in schemas the
// user may not see are left out.
func (a *API) getPartitions(w http.ResponseWriter, r *http.Request, rc *Req) error {
	t, err := a.resolveTarget(r, rc, true)
	if err != nil {
		return err
	}
	table := r.URL.Query().Get("table")
	if table == "" || len(table) > 128 {
		return invalid("table", "table is required")
	}
	rc.Target += " table:" + table
	pr, ok := t.drv.(driver.PartitionReader)
	if !ok {
		return errorf(http.StatusUnprocessableEntity, "not_supported", "partitions are shown for PostgreSQL only")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	p, found, err := pr.Partitioning(ctx, db, t.schema, table)
	if err != nil {
		return dbError(rc, err)
	}
	if !found {
		return errNotFound
	}
	visible := func(schema string) bool { return rc.Principal.CanSeeSchema(t.conn.ID, t.database, schema) }
	if p.Parent != nil && !visible(p.Parent.Schema) {
		p.Parent = nil
	}
	shown := p.Partitions[:0]
	for _, x := range p.Partitions {
		if visible(x.Schema) {
			shown = append(shown, x)
		}
	}
	p.Partitions = shown
	writeJSON(w, http.StatusOK, p)
	return nil
}
