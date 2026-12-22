package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/katbyte/forgejo-mcp/sdk/forgejo"
	"github.com/katbyte/pandorest/client"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// secretRow is one secret Actions hands to workflows; its value is never shown.
type secretRow struct {
	Name    string `json:"name"`
	Created string `json:"created,omitempty"`
}

// secretsIn lists the secrets of a place. Forgejo keeps a list for a repository and an organization, not for a user's own.
func (r *registry) secretsIn(ctx context.Context, at place) ([]forgejo.Secret, error) {
	switch at.kind {
	case "repo":
		return everyRow(5000, r.fj.RepoListActionsSecretsEach(ctx, at.repo.Owner, at.repo.Name))
	case "org":
		return everyRow(5000, r.fj.OrgListActionsSecretsEach(ctx, at.org))
	}

	return nil, errors.New("a user's own secrets are not listed by Forgejo: they can be set and deleted by name, not read")
}

// variableRow is one variable Actions hands to workflows.
type variableRow struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// variableGet reads one variable of a place; one not there is nil, not an error.
func (r *registry) variableGet(ctx context.Context, at place, name string) (*forgejo.ActionVariable, error) {
	var got *forgejo.ActionVariable
	var err error
	switch at.kind {
	case "repo":
		res, e := r.fj.GetRepoVariable(ctx, at.repo.Owner, at.repo.Name, name)
		got, err = res.Answer, e
	case "org":
		res, e := r.fj.GetOrgVariable(ctx, at.org, name)
		got, err = res.Answer, e
	default:
		res, e := r.fj.GetUserVariable(ctx, name)
		got, err = res.Answer, e
	}
	switch {
	case client.IsNotFound(err):
		return nil, nil //nolint:nilnil // no variable by that name is an answer, not a failure
	case err != nil:
		return nil, fmt.Errorf("the variable %s of %s could not be read: %w", name, at.what, refusal(err))
	}

	return got, nil
}

// runnerRow is one runner that takes the jobs of a place's workflows.
type runnerRow struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Status      string   `json:"status"                jsonschema:"online, offline, idle or active"`
	Labels      []string `json:"labels,omitempty"      jsonschema:"what it says it can run; a job runs on one with every label it asks for"`
	Version     string   `json:"version,omitempty"`
	Ephemeral   bool     `json:"ephemeral,omitempty"   jsonschema:"it takes one job and is then removed"`
	Repo        int64    `json:"repo,omitempty"        jsonschema:"the number of the repository it belongs to, when one"`
	Owner       int64    `json:"owner,omitempty"       jsonschema:"the number of the user or organization it belongs to, when one"`
}

func runnerRowOf(a *forgejo.ActionRunner) runnerRow {
	return runnerRow{ID: a.Id, Name: a.Name, Description: a.Description, Status: a.Status, Labels: a.Labels, Version: a.Version, Ephemeral: a.Ephemeral, Repo: a.RepoId, Owner: a.OwnerId}
}

// runnerGet reads one runner of a place, and says plainly when there is none by that id.
func (r *registry) runnerGet(ctx context.Context, at place, id int64) (*forgejo.ActionRunner, error) {
	if id <= 0 {
		return nil, errors.New("id is required: the runner, by its id as action_runners gives it")
	}
	key := strconv.FormatInt(id, 10)
	var got *forgejo.ActionRunner
	var err error
	switch at.kind {
	case "repo":
		res, e := r.fj.GetRepoRunner(ctx, at.repo.Owner, at.repo.Name, key)
		got, err = res.Answer, e
	case "org":
		res, e := r.fj.GetOrgRunner(ctx, at.org, key)
		got, err = res.Answer, e
	case "mine":
		res, e := r.fj.GetUserRunner(ctx, key)
		got, err = res.Answer, e
	default:
		res, e := r.fj.GetAdminRunner(ctx, key)
		got, err = res.Answer, e
	}
	switch {
	case client.IsNotFound(err):
		return nil, fmt.Errorf("there is no runner %d among the runners of %s: action_runners lists them", id, at.what)
	case err != nil:
		return nil, fmt.Errorf("runner %d could not be read: %w", id, refusal(err))
	}

	return got, nil
}

//nolint:gocyclo,maintidx // nine tools registered in one function, each a handler of its own: the count is theirs added up
func registerActionSettingTools(r *registry) {
	type secretsOut struct {
		Secrets []secretRow `json:"secrets"`
	}
	add(r, readTool, &mcp.Tool{
		Name:        "action_secrets",
		Description: "List the names of the secrets a repository's or an organization's workflows are given. Their values are never shown: Forgejo does not hand them out.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in actionPlace) (*mcp.CallToolResult, secretsOut, error) {
		at, err := r.placeOf(ctx, in, false)
		if err != nil {
			return nil, secretsOut{}, err
		}
		got, err := r.secretsIn(ctx, at)
		if err != nil {
			return nil, secretsOut{}, fmt.Errorf("the secrets of %s could not be listed: %w", at.what, refusal(err))
		}
		out := secretsOut{Secrets: make([]secretRow, 0, len(got))}
		for _, s := range got {
			out.Secrets = append(out.Secrets, secretRow{Name: s.Name, Created: when(s.CreatedAt)})
		}

		return nil, out, nil
	})

	type secretOut struct {
		Secret  string   `json:"secret"`
		Changes []string `json:"changes"`
		DryRun  bool     `json:"dry_run,omitempty"`
		Note    string   `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "action_secret_set",
		Description: "Set a secret the workflows of a repository, an organization's repositories or the token's own user's are given, making it or replacing its value. The value is sent and never shown back.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace
		dryRunArg

		Name  string  `json:"name"            jsonschema:"its name, as workflows read it: letters, digits and _, not starting with a digit, FORGEJO_, GITEA_ or GITHUB_"`
		Value *string `json:"value,omitempty" jsonschema:"its value"`
		From  string  `json:"from,omitempty"  jsonschema:"in place of value, a file on the machine this server runs on, by its full path, whose whole content is the value, as for a key"`
	},
	) (*mcp.CallToolResult, secretOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, false)
		if err != nil {
			return nil, secretOut{}, err
		}
		name, err := required(in.Name, "name", "the secret's name")
		if err != nil {
			return nil, secretOut{}, err
		}
		var value string
		switch from := strings.TrimSpace(in.From); {
		case in.Value != nil && from != "":
			return nil, secretOut{}, errors.New("give value or from, not both")
		case in.Value != nil:
			value = *in.Value
		case from != "":
			raw, gerr := readFrom(from)
			if gerr != nil {
				return nil, secretOut{}, gerr
			}
			value = string(raw)
		default:
			return nil, secretOut{}, errors.New("value is required: the secret's value, or from, a file holding it")
		}
		if value == "" {
			return nil, secretOut{}, errors.New("the value is empty: Forgejo keeps no empty secret; action_secret_delete takes one away")
		}
		out := secretOut{Secret: name, Changes: []string{}, DryRun: in.DryRun}
		if in.DryRun {
			said := fmt.Sprintf("set the secret %s of %s", name, at.what)
			if names, err := r.secretsIn(ctx, at); err == nil {
				said = fmt.Sprintf("make the secret %s of %s", name, at.what)
				for _, s := range names {
					if strings.EqualFold(s.Name, name) {
						said = fmt.Sprintf("replace the value of the secret %s of %s", name, at.what)
					}
				}
			}
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		body := forgejo.CreateOrUpdateSecretOption{Data: value}
		var resp *http.Response
		switch at.kind {
		case "repo":
			res, e := r.fj.UpdateRepoSecret(ctx, at.repo.Owner, at.repo.Name, name, body)
			resp, err = res.HttpResponse, e
		case "org":
			res, e := r.fj.UpdateOrgSecret(ctx, at.org, name, body)
			resp, err = res.HttpResponse, e
		default:
			res, e := r.fj.UpdateUserSecret(ctx, name, body)
			resp, err = res.HttpResponse, e
		}
		if err != nil {
			return nil, out, fmt.Errorf("the secret %s was not set: %w", name, refusal(err))
		}
		said := fmt.Sprintf("replace the value of the secret %s of %s", name, at.what)
		if resp != nil && resp.StatusCode == http.StatusCreated {
			said = fmt.Sprintf("make the secret %s of %s", name, at.what)
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "action_secret_delete",
		Description: "Delete a secret the workflows of a repository, an organization's repositories or the token's own user's are given. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace
		confirmArg

		Name string `json:"name" jsonschema:"the secret, by its name"`
	},
	) (*mcp.CallToolResult, secretOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, false)
		if err != nil {
			return nil, secretOut{}, err
		}
		name, err := required(in.Name, "name", "the secret's name")
		if err != nil {
			return nil, secretOut{}, err
		}
		if names, err := r.secretsIn(ctx, at); err == nil {
			found := false
			for _, s := range names {
				if strings.EqualFold(s.Name, name) {
					found, name = true, s.Name
				}
			}
			if !found {
				return nil, secretOut{}, fmt.Errorf("%s has no secret %s: action_secrets lists them", at.what, name)
			}
		}
		out := secretOut{Secret: name, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the secret %s of %s", name, at.what)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		switch at.kind {
		case "repo":
			_, err = r.fj.DeleteRepoSecret(ctx, at.repo.Owner, at.repo.Name, name)
		case "org":
			_, err = r.fj.DeleteOrgSecret(ctx, at.org, name)
		default:
			_, err = r.fj.DeleteUserSecret(ctx, name)
		}
		switch {
		case client.IsNotFound(err):
			return nil, out, fmt.Errorf("%s has no secret %s", at.what, name)
		case err != nil:
			return nil, out, fmt.Errorf("the secret %s was not deleted: %w", name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))

		return nil, out, nil
	})

	type variablesOut struct {
		Variables []variableRow `json:"variables"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "action_variables",
		Description: "List the variables the workflows of a repository, an organization's repositories or the token's own user's are given, with their values; or with name, one of them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace

		Name string `json:"name,omitempty" jsonschema:"only this variable"`
		pageArg
	},
	) (*mcp.CallToolResult, variablesOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, false)
		if err != nil {
			return nil, variablesOut{}, err
		}
		if name := strings.TrimSpace(in.Name); name != "" {
			got, gerr := r.variableGet(ctx, at, name)
			switch {
			case gerr != nil:
				return nil, variablesOut{}, gerr
			case got == nil:
				return nil, variablesOut{}, fmt.Errorf("%s has no variable %s", at.what, name)
			}

			return nil, variablesOut{Variables: []variableRow{{Name: got.Name, Value: got.Data}}, Total: 1}, nil
		}
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.ActionVariable, int, error) {
			switch at.kind {
			case "repo":
				got, gerr := r.fj.GetRepoVariablesListWindow(ctx, at.repo.Owner, at.repo.Name, offset, limit)

				return got.Items, got.Total, gerr
			case "org":
				got, gerr := r.fj.GetOrgVariablesListWindow(ctx, at.org, offset, limit)

				return got.Items, got.Total, gerr
			}
			got, gerr := r.fj.GetUserVariablesListWindow(ctx, offset, limit)

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, variablesOut{}, fmt.Errorf("the variables of %s could not be listed: %w", at.what, refusal(err))
		}
		out := variablesOut{Variables: make([]variableRow, 0, len(rows)), pageOut: page}
		for _, v := range rows {
			out.Variables = append(out.Variables, variableRow{Name: v.Name, Value: v.Data})
		}

		return nil, out, nil
	})

	type variableOut struct {
		Variable *variableRow `json:"variable,omitempty" jsonschema:"the variable as Forgejo has it now, read back"`
		Changes  []string     `json:"changes"`
		DryRun   bool         `json:"dry_run,omitempty"`
		Note     string       `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "action_variable_set",
		Description: "Set a variable the workflows of a repository, an organization's repositories or the token's own user's are given, making it if it is not there; or rename it. It is read back afterwards.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace
		dryRunArg

		Name    string  `json:"name"               jsonschema:"its name, as workflows read it"`
		Value   *string `json:"value,omitempty"    jsonschema:"its value; required to make one"`
		NewName string  `json:"new_name,omitempty" jsonschema:"rename it to this"`
	},
	) (*mcp.CallToolResult, variableOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, false)
		if err != nil {
			return nil, variableOut{}, err
		}
		name, err := required(in.Name, "name", "the variable's name")
		if err != nil {
			return nil, variableOut{}, err
		}
		if in.Value != nil && *in.Value == "" {
			return nil, variableOut{}, errors.New("value is empty: Forgejo keeps no empty variable; action_variable_delete takes one away")
		}
		now, err := r.variableGet(ctx, at, name)
		if err != nil {
			return nil, variableOut{}, err
		}
		rename := strings.TrimSpace(in.NewName)
		out := variableOut{Changes: []string{}, DryRun: in.DryRun}
		c := &changes{dryRun: in.DryRun}
		if now == nil {
			switch {
			case rename != "":
				return nil, out, fmt.Errorf("%s has no variable %s to rename", at.what, name)
			case in.Value == nil:
				return nil, out, fmt.Errorf("%s has no variable %s yet: value is required to make it", at.what, name)
			}
			c.line("make the variable %s of %s", name, at.what)
		} else {
			out.Variable = &variableRow{Name: now.Name, Value: now.Data}
			if rename != "" && rename != now.Name {
				c.line("rename the variable %s to %s", now.Name, rename)
			}
			if in.Value != nil && *in.Value != now.Data {
				c.line("change the value of %s from %q to %q", now.Name, now.Data, *in.Value)
			}
		}
		out.Changes = c.list()
		if !c.any() {
			if in.Value == nil && rename == "" {
				return nil, out, errNothingToChange
			}
			out.Note = "nothing to do: it is that way already"

			return nil, out, nil
		}
		if in.DryRun {
			return nil, out, nil
		}
		if now == nil {
			body := forgejo.CreateVariableOption{Value: *in.Value}
			switch at.kind {
			case "repo":
				_, err = r.fj.CreateRepoVariable(ctx, at.repo.Owner, at.repo.Name, name, body)
			case "org":
				_, err = r.fj.CreateOrgVariable(ctx, at.org, name, body)
			default:
				_, err = r.fj.CreateUserVariable(ctx, name, body)
			}
		} else {
			// Forgejo needs the value with every change, so the one it has goes back unless another is given
			body := forgejo.UpdateVariableOption{Name: cmp.Or(rename, now.Name), Value: now.Data}
			if in.Value != nil {
				body.Value = *in.Value
			}
			switch at.kind {
			case "repo":
				_, err = r.fj.UpdateRepoVariable(ctx, at.repo.Owner, at.repo.Name, now.Name, body)
			case "org":
				_, err = r.fj.UpdateOrgVariable(ctx, at.org, now.Name, body)
			default:
				_, err = r.fj.UpdateUserVariable(ctx, now.Name, body)
			}
		}
		if err != nil {
			return nil, variableOut{Variable: out.Variable, Changes: []string{}}, fmt.Errorf("the variable %s of %s was not set: %w", name, at.what, refusal(err))
		}
		back, err := r.variableGet(ctx, at, cmp.Or(rename, name))
		if err == nil && back != nil {
			out.Variable = &variableRow{Name: back.Name, Value: back.Data}
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "action_variable_delete",
		Description: "Delete a variable the workflows of a repository, an organization's repositories or the token's own user's are given. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace
		confirmArg

		Name string `json:"name" jsonschema:"the variable, by its name"`
	},
	) (*mcp.CallToolResult, variableOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, false)
		if err != nil {
			return nil, variableOut{}, err
		}
		name, err := required(in.Name, "name", "the variable's name")
		if err != nil {
			return nil, variableOut{}, err
		}
		now, err := r.variableGet(ctx, at, name)
		switch {
		case err != nil:
			return nil, variableOut{}, err
		case now == nil:
			return nil, variableOut{}, fmt.Errorf("%s has no variable %s: action_variables lists them", at.what, name)
		}
		out := variableOut{Variable: &variableRow{Name: now.Name, Value: now.Data}, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("delete the variable %s of %s", now.Name, at.what)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		switch at.kind {
		case "repo":
			_, err = r.fj.DeleteRepoVariable(ctx, at.repo.Owner, at.repo.Name, now.Name)
		case "org":
			_, err = r.fj.DeleteOrgVariable(ctx, at.org, now.Name)
		default:
			_, err = r.fj.DeleteUserVariable(ctx, now.Name)
		}
		if err != nil {
			return nil, out, fmt.Errorf("the variable %s was not deleted: %w", now.Name, refusal(err))
		}
		out.Changes, out.Variable = append(out.Changes, past(said)), nil

		return nil, out, nil
	})

	type runnersOut struct {
		Runners []runnerRow `json:"runners"`
		pageOut
	}
	add(r, readTool, &mcp.Tool{
		Name:        "action_runners",
		Description: "List the runners that take the jobs of a repository's, an organization's, the token's own user's or the whole instance's workflows: whether each is online and what it can run; or with id, one of them.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace

		ID      int64 `json:"id,omitempty"      jsonschema:"only this runner"`
		Visible bool  `json:"visible,omitempty" jsonschema:"also those of the places above it that it can use, as the instance's for a repository"`
		pageArg
	},
	) (*mcp.CallToolResult, runnersOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, true)
		if err != nil {
			return nil, runnersOut{}, err
		}
		if in.ID > 0 {
			got, gerr := r.runnerGet(ctx, at, in.ID)
			if gerr != nil {
				return nil, runnersOut{}, gerr
			}

			return nil, runnersOut{Runners: []runnerRow{runnerRowOf(got)}, Total: 1}, nil
		}
		visible := &in.Visible
		rows, page, err := windowOf(ctx, in.pageArg, func(ctx context.Context, offset, limit int) ([]forgejo.ActionRunner, int, error) {
			switch at.kind {
			case "repo":
				got, gerr := r.fj.GetRepoRunnersWindow(ctx, at.repo.Owner, at.repo.Name, offset, limit, forgejo.GetRepoRunnersOptions{Visible: visible})

				return got.Items, got.Total, gerr
			case "org":
				got, gerr := r.fj.GetOrgRunnersWindow(ctx, at.org, offset, limit, forgejo.GetOrgRunnersOptions{Visible: visible})

				return got.Items, got.Total, gerr
			case "mine":
				got, gerr := r.fj.GetUserRunnersWindow(ctx, offset, limit, forgejo.GetUserRunnersOptions{Visible: visible})

				return got.Items, got.Total, gerr
			}
			got, gerr := r.fj.GetAdminRunnersWindow(ctx, offset, limit, forgejo.GetAdminRunnersOptions{Visible: visible})

			return got.Items, got.Total, gerr
		})
		if err != nil {
			return nil, runnersOut{}, fmt.Errorf("the runners of %s could not be listed: %w", at.what, refusal(err))
		}
		out := runnersOut{Runners: make([]runnerRow, 0, len(rows)), pageOut: page}
		for i := range rows {
			out.Runners = append(out.Runners, runnerRowOf(&rows[i]))
		}

		return nil, out, nil
	})

	type runnerOut struct {
		Runner  *runnerRow `json:"runner,omitempty"`
		UUID    string     `json:"uuid,omitempty"    jsonschema:"what the runner is known by"`
		Token   string     `json:"token,omitempty"   jsonschema:"the runner's own key, shown only this once"`
		Changes []string   `json:"changes"`
		DryRun  bool       `json:"dry_run,omitempty"`
		Note    string     `json:"note,omitempty"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "action_runner_register",
		Description: "Register a runner to take the jobs of a repository's, an organization's, the token's own user's or the whole instance's workflows. The answer holds its uuid and its key, shown only this once, for the runner's own setup.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace
		dryRunArg

		Name        string `json:"name"                  jsonschema:"what to call it; names need not be unique"`
		Description string `json:"description,omitempty"`
		Ephemeral   bool   `json:"ephemeral,omitempty"   jsonschema:"it takes one job and is then removed"`
	},
	) (*mcp.CallToolResult, runnerOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, true)
		if err != nil {
			return nil, runnerOut{}, err
		}
		name, err := required(in.Name, "name", "what to call the runner")
		if err != nil {
			return nil, runnerOut{}, err
		}
		out := runnerOut{Changes: []string{}, DryRun: in.DryRun}
		said := fmt.Sprintf("register the runner %s for the workflows of %s", name, at.what)
		if in.Ephemeral {
			said += ", for one job"
		}
		if in.DryRun {
			out.Changes = append(out.Changes, "would "+said)

			return nil, out, nil
		}
		body := forgejo.RegisterRunnerOptions{Name: name, Description: strings.TrimSpace(in.Description), Ephemeral: new(in.Ephemeral)}
		var got *forgejo.RegisterRunnerResponse
		switch at.kind {
		case "repo":
			res, e := r.fj.RegisterRepoRunner(ctx, at.repo.Owner, at.repo.Name, body)
			got, err = res.Answer, e
		case "org":
			res, e := r.fj.RegisterOrgRunner(ctx, at.org, body)
			got, err = res.Answer, e
		case "mine":
			res, e := r.fj.RegisterUserRunner(ctx, body)
			got, err = res.Answer, e
		default:
			res, e := r.fj.RegisterAdminRunner(ctx, body)
			got, err = res.Answer, e
		}
		if err != nil {
			return nil, out, fmt.Errorf("the runner %s was not registered: %w", name, refusal(err))
		}
		out.Changes = append(out.Changes, past(said))
		out.UUID, out.Token = got.Uuid, got.Token
		out.Note = "keep the token: Forgejo does not show it again"
		if back, err := r.runnerGet(ctx, at, got.Id); err == nil {
			row := runnerRowOf(back)
			out.Runner = &row
		}

		return nil, out, nil
	})

	add(r, deleteTool, &mcp.Tool{
		Name:        "action_runner_delete",
		Description: "Remove a runner, so it takes no more jobs and its key no longer works. Without confirm nothing is done.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		actionPlace
		confirmArg

		ID int64 `json:"id" jsonschema:"the runner, by its id"`
	},
	) (*mcp.CallToolResult, runnerOut, error) {
		at, err := r.placeOf(ctx, in.actionPlace, true)
		if err != nil {
			return nil, runnerOut{}, err
		}
		now, err := r.runnerGet(ctx, at, in.ID)
		if err != nil {
			return nil, runnerOut{}, err
		}
		was := runnerRowOf(now)
		out := runnerOut{Runner: &was, Changes: []string{}, DryRun: !in.Confirm}
		said := fmt.Sprintf("remove the runner %s, %s", was.Name, was.Status)
		if !in.Confirm {
			out.Changes = append(out.Changes, "would "+said)
			out.Note = "nothing was done: call again with confirm to do it"

			return nil, out, nil
		}
		key := strconv.FormatInt(now.Id, 10)
		switch at.kind {
		case "repo":
			_, err = r.fj.DeleteRepoRunner(ctx, at.repo.Owner, at.repo.Name, key)
		case "org":
			_, err = r.fj.DeleteOrgRunner(ctx, at.org, key)
		case "mine":
			_, err = r.fj.DeleteUserRunner(ctx, key)
		default:
			_, err = r.fj.DeleteAdminRunner(ctx, key)
		}
		if err != nil {
			return nil, out, fmt.Errorf("runner %d was not removed: %w", now.Id, refusal(err))
		}
		out.Changes, out.Runner = append(out.Changes, past(said)), nil

		return nil, out, nil
	})
}
