package tools

import "github.com/katbyte/forgejo-mcp/sdk/forgejo"

// userRow is one user or organization in a list.
type userRow struct {
	Login      string `json:"login"                jsonschema:"the name every tool takes"`
	ID         int64  `json:"id"`
	FullName   string `json:"full_name,omitempty"`
	Admin      bool   `json:"admin,omitempty"      jsonschema:"an administrator of the whole server"`
	Restricted bool   `json:"restricted,omitempty" jsonschema:"sees only what it was given access to"`
	Visibility string `json:"visibility,omitempty" jsonschema:"limited or private, for one not everyone can see; left out for public"`
	Inactive   bool   `json:"inactive,omitempty"   jsonschema:"has not confirmed its email, or was made inactive by an administrator"`
}

func userRowOf(u *forgejo.User) userRow {
	row := userRow{Login: u.Login, ID: u.Id, FullName: u.FullName, Admin: u.IsAdmin, Restricted: u.Restricted, Inactive: !u.Active}
	if u.Visibility != "public" {
		row.Visibility = u.Visibility
	}

	return row
}

func userRowsOf(all []forgejo.User) []userRow {
	rows := make([]userRow, 0, len(all))
	for i := range all {
		rows = append(rows, userRowOf(&all[i]))
	}

	return rows
}

// userListOut is what every list of users answers.
type userListOut struct {
	Users []userRow `json:"users"`
	pageOut
}
