package cli

var operations = map[string]operation{
	"dialog ensure-personal": {
		method:  "PUT",
		path:    "/api/dialog/v1/dialog/personal/ensure",
		summary: "Ensure a personal dialog in an existing space",
	},
	"dialog create-group": {
		method:  "POST",
		path:    "/api/dialog/v1/dialog/group/create",
		summary: "Create a group dialog with explicit participants",
	},
	"dialog get": {
		method:  "GET",
		path:    "/api/dialog/v1/dialog/get/{id}",
		summary: "Read the dialog as an authorized participant",
	},
	"dialog send": {
		method:  "POST",
		path:    "/api/dialog/v1/message/create",
		summary: "Send an idempotent message in the authenticated user dialog",
	},
	"dialog get-message": {
		method:  "GET",
		path:    "/api/dialog/v1/message/get/{id}",
		summary: "Read a visible dialog message",
	},
}
