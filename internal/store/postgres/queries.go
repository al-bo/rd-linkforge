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

	userByEmailQuery = `
		SELECT id::text, email, password_hash, created_at
		FROM users
		WHERE lower(email) = lower($1)
	`

	createUserQuery = `
		INSERT INTO users(email, password_hash)
		VALUES ($1, $2)
		RETURNING id::text, created_at
	`
)
