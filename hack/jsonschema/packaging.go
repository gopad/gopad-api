package main

// packagingProfiles are the files of packaging/config: the server file of the
// package, generated from the same tree as config/config.yml with the paths of
// an installed package.
func packagingProfiles() map[string]profile {
	return map[string]profile{
		"server.yaml": {
			values: map[string]any{
				"database.name":       "/var/lib/gopad/gopad.sqlite3",
				"authz.driver":        "sqlite3",
				"authz.name":          "/var/lib/gopad/authz.sqlite3",
				"queue.embedded.path": "/var/lib/gopad/queue",
				"upload.path":         "/var/lib/gopad/uploads/",
			},
		},
	}
}
