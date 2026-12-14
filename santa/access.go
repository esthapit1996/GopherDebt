package santa

import (
	"os"
	"strings"
)

// IsOrganizer reports whether the account may see and run Secret Santa. Organizers are the emails in
// SANTA_ORGANIZERS (comma separated, a Fly secret, so they stay out of this public repo). Unset means
// nobody: the feature is off.
func IsOrganizer(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return false
	}
	for _, organizer := range strings.Split(os.Getenv("SANTA_ORGANIZERS"), ",") {
		if strings.ToLower(strings.TrimSpace(organizer)) == email {
			return true
		}
	}
	return false
}
