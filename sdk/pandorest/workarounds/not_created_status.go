package workarounds

import pandorest "github.com/katbyte/pandorest/importer/workarounds"

// notCreatedStatus gives the calls the document says answer 201 the status they really answer.
var notCreatedStatus = pandorest.WrongStatus(pandorest.About{
	Name:    Service + "-not-created-status",
	Service: Service,
	Bug:     "POST /packages/{owner}/{type}/{name}/-/unlink and DELETE /admin/quota/groups/{quotagroup}/rules/{quotarule} answer 204, and POST /user/gpg_key_verify answers 200, where the document declares 201 for all three, so a call that worked reads as refused.",
}, 201, map[int][]string{
	204: {"POST /api/v1/packages/{owner}/{type}/{name}/-/unlink", "DELETE /api/v1/admin/quota/groups/{quotagroup}/rules/{quotarule}"},
	200: {"POST /api/v1/user/gpg_key_verify"},
})
