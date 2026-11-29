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

	createLinkQuery = `
		INSERT INTO links(code, target_url, owner_id, created_at, expires_at)
		VALUES ($1, $2, $3, COALESCE($4, now()), $5)
		RETURNING id, created_at
	`

	listByOwnerQuery = `
		SELECT id, code, target_url, owner_id, created_at, expires_at
		FROM links
		WHERE owner_id = $1 AND id > $2
		ORDER BY id ASC
		LIMIT $3
	`
)
