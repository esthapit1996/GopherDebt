package db

import (
	"database/sql"

	"github.com/lib/pq"

	"gopherdebt/models"
)

func CreateGroup(db *sql.DB, name, description, emoji string, createdBy int) (*models.Group, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Default emoji if not provided
	if emoji == "" {
		emoji = "💰"
	}

	var group models.Group
	err = tx.QueryRow(
		`INSERT INTO groups (name, description, emoji, created_by) VALUES ($1, $2, $3, $4) RETURNING id, name, description, COALESCE(emoji, '💰'), created_by, created_at, updated_at`,
		name, description, emoji, createdBy,
	).Scan(&group.ID, &group.Name, &group.Description, &group.Emoji, &group.CreatedBy, &group.CreatedAt, &group.UpdatedAt)
	if err != nil {
		return nil, err
	}

	_, err = tx.Exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group.ID, createdBy)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &group, nil
}

func GetGroupByID(d *sql.DB, groupID int) (*models.Group, error) {
	return retry("GetGroupByID", func() (*models.Group, error) {
		var group models.Group
		var description sql.NullString

		err := d.QueryRow(
			`SELECT id, name, description, COALESCE(emoji, '💰'), created_by, created_at, updated_at FROM groups WHERE id = $1`,
			groupID,
		).Scan(&group.ID, &group.Name, &description, &group.Emoji, &group.CreatedBy, &group.CreatedAt, &group.UpdatedAt)
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if description.Valid {
			group.Description = description.String
		}

		members, err := GetGroupMembers(d, groupID)
		if err != nil {
			return nil, err
		}
		group.Members = members
		return &group, nil
	})
}

func GetUserGroups(d *sql.DB, userID int) ([]models.Group, error) {
	return retry("GetUserGroups", func() ([]models.Group, error) {
		rows, err := d.Query(
			`SELECT g.id, g.name, g.description, COALESCE(g.emoji, '💰'), g.created_by, g.created_at, g.updated_at
		 FROM groups g INNER JOIN group_members gm ON g.id = gm.group_id
		 WHERE gm.user_id = $1 ORDER BY gm.sort_order ASC NULLS FIRST, g.created_at DESC, g.id DESC`,
			userID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		groups := []models.Group{} // never nil: an empty list is [] in the API, not null
		for rows.Next() {
			var group models.Group
			var description sql.NullString
			if err := rows.Scan(&group.ID, &group.Name, &description, &group.Emoji, &group.CreatedBy, &group.CreatedAt, &group.UpdatedAt); err != nil {
				return nil, err
			}
			if description.Valid {
				group.Description = description.String
			}
			groups = append(groups, group)
		}
		return groups, rows.Err()
	})
}

// SetGroupOrder saves the user's own order of their groups: group_ids[0] shows first. Send the
// whole list. IDs of groups the user isn't in are ignored, and a group left out keeps its old
// sort_order (so it may tie with a listed one; ties fall back to newest first).
func SetGroupOrder(d *sql.DB, user_id int, group_ids []int) error {
	ids := make([]int64, len(group_ids))
	for i, id := range group_ids {
		ids[i] = int64(id)
	}
	_, err := d.Exec(
		`UPDATE group_members gm SET sort_order = o.position
		 FROM unnest($2::int[]) WITH ORDINALITY AS o(group_id, position)
		 WHERE gm.user_id = $1 AND gm.group_id = o.group_id`,
		user_id, pq.Array(ids),
	)
	return err
}

func UpdateGroup(db *sql.DB, groupID int, name, description string) (*models.Group, error) {
	var group models.Group
	err := db.QueryRow(
		`UPDATE groups SET name = $1, description = $2, updated_at = NOW() WHERE id = $3 RETURNING id, name, description, COALESCE(emoji, '💰'), created_by, created_at, updated_at`,
		name, description, groupID,
	).Scan(&group.ID, &group.Name, &group.Description, &group.Emoji, &group.CreatedBy, &group.CreatedAt, &group.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	members, err := GetGroupMembers(db, groupID)
	if err != nil {
		return nil, err
	}
	group.Members = members
	return &group, nil
}

func AddGroupMember(db *sql.DB, groupID, userID int) error {
	_, err := db.Exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, groupID, userID)
	return err
}

func RemoveGroupMember(db *sql.DB, groupID, userID int) error {
	result, err := db.Exec(`DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`, groupID, userID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func GetGroupMembers(d *sql.DB, groupID int) ([]models.User, error) {
	return retry("GetGroupMembers", func() ([]models.User, error) {
		rows, err := d.Query(
			`SELECT u.id, u.email, u.name, COALESCE(u.avatar, ''), u.created_at, u.updated_at
		 FROM users u INNER JOIN group_members gm ON u.id = gm.user_id
		 WHERE gm.group_id = $1 ORDER BY u.name`,
			groupID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		members := []models.User{} // never nil: an empty list is [] in the API, not null
		for rows.Next() {
			var user models.User
			if err := rows.Scan(&user.ID, &user.Email, &user.Name, &user.Avatar, &user.CreatedAt, &user.UpdatedAt); err != nil {
				return nil, err
			}
			members = append(members, user)
		}
		return members, rows.Err()
	})
}

func IsGroupMember(d *sql.DB, groupID, userID int) (bool, error) {
	return retry("IsGroupMember", func() (bool, error) {
		var exists bool
		err := d.QueryRow(
			`SELECT EXISTS(SELECT 1 FROM group_members WHERE group_id = $1 AND user_id = $2)`,
			groupID, userID,
		).Scan(&exists)
		return exists, err
	})
}

func DeleteGroup(db *sql.DB, groupID int) error {
	result, err := db.Exec(`DELETE FROM groups WHERE id = $1`, groupID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}
