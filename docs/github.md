# GitHub integration

Orbit uses one GitHub App per workspace. Workspace owners and admins start App registration in workspace settings. GitHub returns the App credentials to Orbit. Orbit saves the App ID and encrypts the private key and webhook secret in its database. Each project then selects an installed repository and an issue label. No repository webhook and no Orbit API token are needed.

## Server setup

1. Give Orbit a public HTTPS URL that serves both the UI and `/api/v1/integrations/github/webhook` to GitHub. In production, set the server's canonical `ORBIT_PUBLIC_ORIGIN=https://orbit.example.com`. For local testing, use a public HTTPS tunnel to the Orbit web server with its `/api` proxy; Orbit uses the HTTPS domain open in your browser when you start App registration.
2. Generate a 32-byte key with `openssl rand -base64 32`. Store it as `ORBIT_APP_KEY`, or put it in a file and set `ORBIT_APP_KEY_FILE` to the file path. Keep this key outside the database and its backups. Orbit cannot verify webhooks or use the saved App credentials if the key is lost.
3. Restart Orbit. Do not set `GITHUB_CONNECTIONS` or the older `GITHUB_*` connection variables; Orbit no longer reads them.

For local development, `just dev` also loads a root `.env.local` file. Put `ORBIT_APP_KEY=<base64-key>` there. Keep the file private and out of Git. Open Orbit through a public HTTPS tunnel to the web server before you select **Register GitHub App**. You do not need to set `ORBIT_PUBLIC_ORIGIN` to the tunnel URL for this development flow. A plain `http://127.0.0.1` tab cannot register a GitHub App.

## Register the workspace App and connect a project

1. Open **Settings → GitHub** as a workspace owner or admin.
2. Enter a GitHub organization name if the organization should own the App, or leave it blank for a personal App. Select **Register GitHub App**. Orbit sends a private App manifest to GitHub; only the App owner can install it. Approve the registration on GitHub. GitHub sends a one-time code to Orbit, and Orbit stores the App credentials. This needs a reachable HTTPS origin.
3. Select **Install or change repositories** in workspace settings. Install the App on the GitHub account and select the repositories. GitHub sends installation events to Orbit.
4. Open **Tasks → Project settings → GitHub** and refresh after installation. Select a repository and enter a GitHub label, then save. Create the same label in GitHub. You can connect more projects to the same repository if each project uses a different label. A project has one repository connection.
5. Add that label to an issue or pull request. Orbit creates one task in the selected project. Later GitHub edits update its title and body; close and reopen events update its status. A merged pull request completes its task. A pull request closed without a merge cancels its task. Reopening it moves the task to unstarted. Removing the label pauses updates, keeps the task, and shows a **GitHub sync paused** badge. Adding the label again resumes updates on the same task. Do not put two configured project labels on one issue or pull request.

If GitHub rejects the App manifest, fix the problem and select **Register GitHub App** again. A new attempt replaces the pending registration. GitHub sends [`installation` and `installation_repositories` events](https://docs.github.com/en/webhooks/webhook-events-and-payloads#installation) to all GitHub Apps automatically; these events must not appear in the manifest's `default_events` list.

The task title and description are read-only in Orbit. Other task fields remain editable. Orbit does not send task edits to GitHub.

Comments sync both ways, for issues and for pull requests (the pull request conversation; review comments on code lines do not sync):

- A GitHub comment becomes a task comment. It shows the GitHub author's login and avatar, marked **via GitHub**, and links to the author's GitHub profile. A GitHub edit or delete changes or removes that comment in Orbit. Nobody can edit these comments in Orbit. Owners and admins can delete one in Orbit; that removes only the Orbit copy. `@Name` of a workspace member in a GitHub comment mentions that member, and followers are notified as for any comment. The notification shows the GitHub author (for example "octocat (GitHub) commented on a task you follow"), not a member, so every follower and mentioned member gets it, the workspace owner too.
- A comment written in Orbit (also by Donna or through an API token) is posted on GitHub by the workspace App, with a last line "— *name* via Orbit". An edit in Orbit edits the GitHub comment, and a delete in Orbit deletes it. Orbit sends this in the background and retries when GitHub fails, so the comment is saved in Orbit also when GitHub is unavailable. @mentions of members are sent as code (`` `@Name` ``) so they do not notify a GitHub user of that name. Files in a comment are not sent; a reply is posted as a normal comment.
- Orbit stores the GitHub comment ID of each synced comment and ignores the webhook events of the comments its App wrote, so a comment never comes back as a copy.
- While sync is paused (the sync label is removed), comments do not sync in either direction. Comments made during the pause are not copied later.

Limits of comment sync:

- Files in a comment are not sent to GitHub, and a comment with only files is not posted. A reply is posted as a normal comment.
- A comment from GitHub cannot be edited in Orbit. A delete in Orbit removes only the Orbit copy; the GitHub comment stays.
- When a comment that Orbit posted is edited or deleted on GitHub, Orbit ignores it: the Orbit comment does not change.
- Rarely, GitHub can show a comment twice: when the background job fails after GitHub accepted the comment, the retry posts it again.

Comment sync needs the App permissions **Issues: Read and write** and **Pull requests: Read and write** and the **Issue comment** event. A new App gets them from the manifest. For an App registered before, add them on GitHub (App settings → Permissions & events), then accept the new permissions on the installation.

GitHub labels sync one way to the task. On each event Orbit gives the task every GitHub label of the issue or pull request except the project's sync label. A name matches a label of the project without regard to case (`bug` uses an existing `Bug`). If the project has no such label, Orbit creates it with the GitHub color. When a label is removed on GitHub, Orbit removes it from the task, but only if the sync added it: labels added in Orbit stay, also when GitHub has the same label. Orbit never changes labels on GitHub. While sync is paused (the sync label is removed), Orbit does not change the task's labels. A label that the sync adds runs the project's label rules (Project settings → Rules), as a label added in Orbit does.

A labeled pull request creates its own Orbit task, with its GitHub title, body, and pull-request link. Orbit does not search the pull request title, body, or branch for an Orbit task URL. An unlabeled pull request does not create a task. Removing its project label pauses sync, and adding the label again resumes the same task.

If you delete a linked task in Orbit, the next GitHub event with the project label restores that same task and applies the current GitHub title, body, and status. An event without the label keeps the task deleted and pauses sync.

GitHub App registration uses the [GitHub App manifest flow](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-from-a-manifest). GitHub sends signed events as described in its [webhook validation guide](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries). App installation is described in [GitHub's installation guide](https://docs.github.com/en/apps/using-github-apps/installing-your-own-github-app).

## Pull request review

Members read and review the pull requests of a project's repository in Orbit: the list (**Tasks → project → Pull requests**), the viewer with the diff (it opens over the current page), line comments, reviews, **Merge** and the delete of a merged branch. The iPhone app has the same screens. Each member connects their own GitHub account first (**Account settings → GitHub**). Orbit then acts with that person's GitHub token, so GitHub allows only what this person may do on GitHub.

Access is checked twice. First Orbit: the member must see a project that is connected to the repository (private projects too), and must be a member who may use GitHub: guests, suspended members and agents' bot users are refused, also for notices, chat cards and live refresh. Then GitHub: the person's token must be able to read or change the pull request. A suspended member's connection stays but is not used; a member who leaves loses it.

### Which token each GitHub call uses

| Call | Token |
| --- | --- |
| Task, comment and label sync (issues and pull requests, webhooks, comments that Orbit posts) | The workspace App's **installation token**, as before. Nothing else uses it. |
| PR list, pull request, files, contents, merge base, review threads, conversation, viewed files | The member's **user-to-server token** |
| Line comments, replies, edits, deletes, resolve threads, submit or discard a review | The member's user-to-server token |
| **Merge** (`PUT /repos/{owner}/{repo}/pulls/{number}/merge`) | The member's user-to-server token. GitHub allows it only if the App has **Contents: write** and the person has write access to the repository (a user token gets the intersection of both). Orbit sends the head commit that the person saw (`sha`); after new commits GitHub refuses the merge and Orbit asks to refresh. Orbit asks for a confirmation and writes an audit entry (`github.pull.merged`). |
| **Delete a merged branch** (`DELETE /repos/{owner}/{repo}/git/refs/heads/{branch}`) | The member's user-to-server token; only the head branch of a merged pull request in the same repository. Audit entry `github.pull.branch_deleted`. |
| Connect (`/login/oauth/authorize` with PKCE, `/login/oauth/access_token`) and token renewal | The App's OAuth client (Client ID and client secret) |
| Disconnect (`DELETE /applications/{client_id}/token`) | The App's OAuth client, to revoke the member's token |

GitHub references: [permissions of each endpoint for GitHub Apps](https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps), [merge a pull request](https://docs.github.com/en/rest/pulls/pulls#merge-a-pull-request), [delete a reference](https://docs.github.com/en/rest/git/refs#delete-a-reference), [user access tokens](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/authenticating-with-a-github-app-on-behalf-of-a-user), [revoke an app token](https://docs.github.com/en/rest/apps/oauth-applications#delete-an-app-token). Orbit calls only `https://github.com` and `https://api.github.com`; owner, repository and file names never leave the API root.

No agent, MCP tool, API token, sandbox or routine can use a person's GitHub token: every route with a `github` path segment is closed to agent sessions, and API tokens have no GitHub routes. Pull request text is shown as untrusted data: Markdown without raw HTML, and Donna does not read it.

### Secrets

The App private key, the webhook secret, the OAuth client secret and every member token are encrypted with `ORBIT_APP_KEY` (ChaCha20-Poly1305) in the database. They are never in API answers, logs, error text, audit details or exports. A member's token is deleted when they disconnect (and revoked on GitHub) or leave the workspace.

### The App's settings on GitHub

A new App gets these from the manifest: permissions **Issues: Read and write**, **Pull requests: Read and write**, **Contents: Read and write**, **Checks: Read**, **Commit statuses: Read**, **Metadata: Read**; events **Issues**, **Issue comment**, **Pull request**, **Pull request review**, **Pull request review comment**, **Pull request review thread**, **Check suite**, **Check run**, **Status**; and the OAuth callback URL `/api/v1/integrations/github/user/callback` on `ORBIT_PUBLIC_ORIGIN` and, when set, on `ORBIT_PUBLIC_APP_URL` (the second origin of the iPhone app, outside a login gateway: the app's connection returns there). Orbit takes these origins only from its configuration, never from a request. Keep **Expire user authorization tokens** on (the default).

### Upgrade an existing App in place

An App registered before pull request review has no OAuth client. Orbit never replaces an existing App (that would drop its installations, project connections and the sync). An owner or admin (not a custom role with **Manage GitHub and support email**) upgrades it:

1. Deploy the Orbit version with pull request review.
2. On GitHub, open the App's settings. Add the callback URLs that **Settings → GitHub** shows. Keep **Expire user authorization tokens** on.
3. Under **Permissions & events**: keep Issues and Pull requests at Read and write; add Contents (Read and write), Checks (Read), Commit statuses (Read). Keep the events Issues, Issue comment and Pull request; add Pull request review, Pull request review comment, Pull request review thread, Check suite, Check run, Status.
4. Generate a client secret. In **Settings → GitHub**, paste the Client ID and the secret and select **Upgrade GitHub App**. Orbit writes an audit entry (`github.app.upgraded`).
5. The owner of each installation accepts the new permissions on GitHub. Until then, the old permissions stay and the task sync continues.

A lost or leaked client secret: generate a new one on GitHub, then **Settings → GitHub → Replace OAuth client secret** (owners and admins). This disconnects the GitHub account of every member (their tokens belong to the old secret) and writes an audit entry (`github.app.client_replaced`).

Rollout: start with the Slate workspace's App (`orbit-wellrox`), then the other Apps.

### Webhook events and the sync

The new events (`pull_request_review*`, `check_*`, `status`) return 202 before the sync code and change no task, comment or label. `pull_request_review` and `pull_request` make inbox notices: a review requested of you, a review on your pull request, your pull request merged. They go only to members who connected the GitHub account that GitHub names, who may use GitHub and who see a project on the repository; push for them is on by default (**Account settings → Notifications → GitHub pull requests**). Reviews, review comments and pushes refresh open viewers. CI events (`check_suite`, `check_run`, `status`) write no row: the viewer shows new checks on its next refresh.

### Rollback

An older binary refuses the newer schema. Stop Orbit, back up the database, then run `scripts/rollback/20261123100025_github_pull_review.sqlite.sql` (SQLite) or `.postgres.sql` (Postgres), and start the older binary. Lost: members' connections, the OAuth client and pull request notices. The App keeps its added permissions on GitHub until the owner lowers them.
