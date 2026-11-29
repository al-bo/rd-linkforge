// queries.go
package postgres

const (
	deleteLinkQuery = `
        DELETE FROM links
        WHERE id = $1
    `

	linkByCodeQuery = `
        SELECT id, code, target_url, owner_id, created_at, expires_at
        FROM links
        WHERE code = $1
    `
)
