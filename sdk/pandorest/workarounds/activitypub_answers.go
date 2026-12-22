package workarounds

import pandorest "github.com/katbyte/pandorest/importer/workarounds"

// activityPubAnswers hands back what the ActivityPub reads answer as it came: each is a document of its own shape, of which the one declared for all of
// them has a single field, and that of the wrong type.
var activityPubAnswers = pandorest.WrongAnswers(pandorest.About{
	Name:    Service + "-activitypub-answers",
	Service: Service,
	Bug:     "The ActivityPub reads declare an answer of one field, @context as a text: a server sends a list of addresses there, which cannot be read as a text, and an actor, an activity or a note beside it, each of its own shape.",
}, map[string]pandorest.Correction{
	"GET /api/v1/activitypub/actor":                                               {Declared: pandorest.Model("ActivityPub"), Answers: pandorest.JSON()},
	"GET /api/v1/activitypub/repository-id/{repository-id}":                       {Declared: pandorest.Model("ActivityPub"), Answers: pandorest.JSON()},
	"GET /api/v1/activitypub/user-id/{user-id}":                                   {Declared: pandorest.Model("ActivityPub"), Answers: pandorest.JSON()},
	"GET /api/v1/activitypub/user-id/{user-id}/activities/{activity-id}":          {Declared: pandorest.Model("ActivityPub"), Answers: pandorest.JSON()},
	"GET /api/v1/activitypub/user-id/{user-id}/activities/{activity-id}/activity": {Declared: pandorest.Model("ActivityPub"), Answers: pandorest.JSON()},
})
