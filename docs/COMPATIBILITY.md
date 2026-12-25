# Compatibility

Issuetap is a fixture-backed Atlassian lab for local development and CI.
Its goal is measurable compatibility for a documented subset of Jira Cloud
v3 and Confluence Cloud, plus a Data Center v2 **read** path so a DC client
can be developed against it.

It is not Jira. It is not Confluence. A dialect built from published
documentation is still a model, not the product. The DC path makes a Data
Center integration *buildable and regression-tested*; it does **not** make
it *verified*. Anyone shipping DC support still needs one real instance.

Anything outside this document should be treated as unsupported until it
has a fixture, a test, and an explicit compatibility note.

Known Atlassian routes that are not implemented return HTTP 501 with:

```json
{
  "errorMessages": ["issuetap does not implement GET /rest/api/3/dashboard"],
  "errors": {"endpoint": "unsupported_endpoint"},
  "issuetap": {"code": "unsupported_endpoint", "method": "GET", "path": "/rest/api/3/dashboard"}
}
```

A 404 would look like a client bug. A 200 with an invented payload would
look like the endpoint works. `unsupported_endpoint` is the honest gap.

The live inventory is `GET /api/compatibility` and
`internal/api/registry.go` (`Inventory()`). The table below matches that
list. Every **Supported** / **Partial** clause has a test in
`internal/api/contract_test.go`.

## Compatibility Levels

| Level | Meaning |
| --- | --- |
| Supported | Implemented and covered by automated tests. |
| Partial | Useful for smoke tests; not a full provider behaviour model. |
| Unsupported | Known route; returns `unsupported_endpoint`. |
| issuetap | Lab API, not intended to match Atlassian. |

## Cloud v3 (required for v0)

Base path: `/rest/api/3`. Confluence Cloud: `/wiki/rest/api`.

Identities are `accountId`. Issue and comment bodies are ADF. Search is
`POST /search/jql` with `nextPageToken` / `isLast`. Timestamps use the
Jira layout `2006-01-02T15:04:05.000-0700`.

On top of Basic auth, writes may carry issuetap identity headers:
`X-Issuetap-Actor` (a stable opaque slug used as the accountId verbatim;
an unknown slug is auto-provisioned), `X-Issuetap-Actor-Name` (the display
name; a nameless slug gets a deterministic alias), and
`X-Issuetap-Actor-Type` (`agent` or `person`, case-sensitive — absent or
blank means `agent`; `person` provisions the account with `accountType`
"atlassian", the Cloud spelling of a human, so a person declaring a name
through this channel does not render as a bot; any other value is HTTP
400 `X-Issuetap-Actor-Type must be "agent" or "person".`). An existing
slug keeps its account type — the header decides the type of a first-seen
slug only.

| Area | Endpoints | Level | Scope |
| --- | --- | --- | --- |
| Myself | `GET /myself` | Supported | Credential probe. |
| Server info | `GET /serverInfo` | Supported | `serverTitle` is `issuetap`; `deploymentType` is Cloud. |
| Status | `GET /status` | Supported | Localized names; `statusCategory.key` stable. |
| Priority | `GET /priority`, `GET /priority/search` | Supported | Most-urgent first. The search is Cloud's paged list: `values` / `isLast` / `total` / `startAt`. |
| Issue type | `GET /issuetype` | Supported | `hierarchyLevel` present. |
| Resolution | `GET /resolution`, `GET /resolution/search` | Supported | Paged as above. |
| Issue link type | `GET /issueLinkType` | Supported | Cloud default 4: Blocks, Cloners, Duplicate, Relates (ids 10000–10003). |
| Field catalog | `GET /field` | Supported | Names localize. |
| Projects | `GET /project/search`, `GET /project`, `POST /project`, `GET /project/{key}` | Supported | `values` / `isLast` / `total` / `startAt`. POST accepts `key` and `name`; duplicate or invalid key is HTTP 400. |
| Project catalogs | `GET /project/{key}/versions`, `GET /project/{key}/components` | Supported | Issue-derived `{id,name}` arrays (name then id). `released`/`archived` always false; `releaseDate` omitted. Missing project is 404 (same envelope as `GET /project/{key}`). |
| Search | `POST /search/jql` | Supported | JQL subset in `internal/jql`. |
| Count | `POST /search/approximate-count` | Supported | Equals search length. |
| Issue | `GET /issue/{key}` | Supported | `expand=changelog`. |
| Changelog | `GET /issue/{key}/changelog` | Supported | `values` / `total` / `isLast`. |
| Comments | `GET /issue/{key}/comment` | Supported | `startAt` / `maxResults` / `total`. Stored `visibility` (`type` role or group + `value`) and `jsdPublic` are echoed; both keys are omitted when unset. |
| Comment edit / delete | `PUT/DELETE /issue/{key}/comment/{id}` | Supported | PUT replaces the body only; `id`, `author`, `created`, `visibility` and `jsdPublic` stay, `updated` moves. A plain-string body is stored exactly as `POST …/comment` stores one (the Server dialect sends wiki markup, not ADF). DELETE is a real deletion — 204, and the comment is gone from the persist file on the next flush. An unknown comment id or issue key is HTTP 404 on both. |
| Filters | `GET /filter/my` | Supported | |
| Users | `GET /user/search` | Supported | `query=me` is the `/myself` identity. |
| Transitions | `GET/POST /issue/{key}/transitions` | Supported | Synthetic transitions to every other status. GET `?expand=transitions.fields` includes a `fields` object per transition (`{}` when the destination has no screen). POST stores `fields.resolution` by catalog id when the destination screen declares it; a field that is not on that screen is HTTP 400 `errors.<field>`. A required resolution omitted from the body is HTTP 400 `errors.resolution`. Entering done with no resolution (and none required) still fills `10000`. Leaving done clears resolution. `update.comment[].add.body` is stored as a comment. |
| Claim | `POST /issue/{key}/claim` | Supported | **issuetap extension — Atlassian has no such route** (a real-Cloud client falls back to assignee + transition calls). One atomic mutation: assignee = the request actor (`X-Issuetap-Actor`, never a body field) plus the in-progress transition. Body: optional `transitionId` (omitted → the first destination whose `statusCategory.key` is `indeterminate`; none → HTTP 400 `no in-progress transition available`) and `takeOver` (default false). Already in progress and held by another account → HTTP 409 `<KEY> is already claimed by <displayName>`. Same actor → 200 idempotent (no re-transition, no duplicate changelog row). 200 body: `{key, assignee, status, claimedAt}`; `claimedAt` is read from the changelog, not a new stored field. |
| Edit meta | `GET /issue/{key}/editmeta` | Partial | summary, description, labels, priority (+allowedValues), assignee, duedate, parent, issuetype (+allowedValues), fixVersions/components (+allowedValues from the project's issue-derived catalog), plus fixture custom fields (kind schema; option kinds include allowedValues). Not per-screen field config. |
| Create meta | `GET /issue/createmeta` | Partial | projects + types. |
| Create meta fields | `GET /issue/createmeta/{projectIdOrKey}/issuetypes/{id}` | Partial | fields list + startAt/maxResults/total. required/hasDefaultValue derived from CreateIssue (project, summary, issuetype, reporter required; issuetype/reporter/priority have defaults). Optional: description, labels, assignee, duedate, parent, fixVersions, components, plus fixture custom fields. Not per-screen field config. |
| Writes | `POST /issue`, `PUT /issue/{key}`, `POST …/comment`, `PUT …/assignee`, `POST …/attachments`, `POST /issueLink` | Supported | Mutate the in-memory graph. Parent, when set, must exist and be exactly one `hierarchyLevel` above the child (type id, not name). Create 400: `errors.parent` and `errors.parentId`. Edit 400: `errors.pid`. An unknown project key on create is HTTP 400 `errors.project` — nothing is created, no implicit project bootstrap (Cloud semantics; projects come from the fixture, `POST /project`, or the persist file). `fields.issuetype` `{id}` or `{name}` must exist in the catalog (400 `errors.issuetype`); omitted defaults through the catalog — `10003` when present, else the lowest-id level-0 type — never a magic id a shadow eviction (GDK-1284) can dangle. On PUT, `priority`/`issuetype` unknown ids are HTTP 400 `errors.priority` / `errors.issuetype`, not silently stored dangling references. PUT is all-or-nothing: every field validates (a full probe pass) before anything is applied, so a mixed request with one invalid field applies nothing and records no changelog row; the first reported error is deterministic (update ops before fields, Cloud's order; then fields in sorted key order). POST and PUT `fields.fixVersions` / `fields.components` is a full replace (same resolver); `update.fixVersions` / `update.components` accepts `add`/`remove`/`set` with `{id}` or `{name}`; `update` on a custom field accepts `set`, and on a multi-select `add`/`remove` with `{id}` or `{value}`. Identity is the project's issue-derived catalog (fixtures have no project version/component list). Unknown id/name is HTTP 400 `errors.fixVersions` / `errors.components`. Stored on the typed arrays, not `Custom`. A field id that is neither on the editable system set nor a registered custom field is HTTP 400 `errors.<field>` (Cloud's screen-or-unknown message) — never a silent `Custom` write. A project with an empty catalog accepts a name as-is. POST comment stores `visibility` (`type` must be role or group, `value` non-empty; no role/group existence check) and maps `properties` `sd.public.comment` `internal` to `jsdPublic` (`!internal`). Invalid `visibility.type` is HTTP 400 `errors.visibility`. POST `/issueLink` writes one element onto each issue, and each element labels the other end by that end's role (Cloud's convention: the issue POSTed as `outwardIssue` carries an `inwardIssue` element and vice versa — measured by `TestGadakLinkRoundTrip`: `gadak link TAP-1 TAP-3 --type blocks` POSTs `outwardIssue` TAP-3 / `inwardIssue` TAP-1, and then TAP-1 shows `outwardIssue` TAP-3 while TAP-3 shows `inwardIssue` TAP-1). Type is `{id}` or `{name}` against the GET catalog; unknown type is HTTP 404 `No issue link type …`. Missing issue is HTTP 404. Self-link is HTTP 400. Duplicate same type/pair/direction is idempotent 201 (no extra element). GET `issuelinks[].type` includes `id`/`inward`/`outward` from that catalog when the stored name matches. |
| Attachments | `GET /attachment/{id}`, `GET /attachment/content/{id}` | Supported | 302 to `/file/{uuid}/binary?name=`; the target serves the stored bytes with `Accept-Ranges`, `Content-Length` and an `ETag` (the content hash), so `Range` gets a 206 and a browser can seek. Upload (`POST …/attachments`) streams to disk and refuses past the configured cap with 413 — never a truncated 200. |
| Dev status | `GET /rest/dev-status/{v}/issue/summary`, `GET /rest/dev-status/{v}/issue/detail`, `POST /rest/dev-status/{v}/issue/link` | Supported | Cloud internal development panel. `{v}` is `latest` or `1.0`. Summary counts stored pull-request, build, and deployment links (build/deployment blocks fill the captured keys only). Detail requires `applicationType` and `dataType` (Cloud's 500 param shape) and serves pull requests; Cloud's detail row vocabulary for builds/deployments was never captured, so those dataTypes serve an empty `detail`. POST upserts one link by URL — `kind` selects `pullrequest` (default), `deployment` (environment + state), or `build` (state, plus url or number). Other `/rest/dev-status/*` subpaths are `unsupported_endpoint` (501). |
| Spaces | `GET /wiki/rest/api/space`, `GET /wiki/rest/api/space/{key}` | Supported | |
| CQL | `GET /wiki/rest/api/content/search` | Supported | `space`, `type`, `lastModified`; `ORDER BY lastmodified [asc|desc]` (asc default) is honored by the sort; an ORDER BY naming any other field is HTTP 400 — never a silent id-order fallback. `_links.next` percent-encodes the cql like Cloud's next links, so a client can follow it verbatim (raw concatenation corrupted any cql carrying spaces, quotes, `%` or `&`). |
| Page | `GET /wiki/rest/api/content/{id}` | Supported | `body.atlas_doc_format`. |
| Page versions | `GET /wiki/rest/api/content/{id}/version` | Supported | Newest-first (`number` desc). `start`/`limit`; `_links.next` uses the same `next=true&cursor=` convention as content/search. Each row has `by`, `when`, `message`, `number`, `minorEdit`. |
| Page comments | `GET /wiki/rest/api/content/{id}/child/comment` | Supported | |
| Wiki writes | `POST /wiki/rest/api/content`, `PUT /wiki/rest/api/content/{id}` | Supported | Create is version 1. Update requires `version.number == current+1` (409 otherwise). `version.message` is stored and served by `/version`. |

JQL subset: `project`, `key`, `updated`, `created`, `status`,
`statusCategory`, `issuetype`/`type`, `priority`, `assignee`, `reporter`,
`summary`, `labels`, `fixVersion`, `component`, `sprint`,
`AND`/`OR`/`NOT`, `IN`, `ORDER BY` (`updated`/`created`/`key`).
Unparseable JQL is HTTP 400 — the server does not silently return every
issue. A clause or ORDER BY naming a field outside that set is HTTP 400
too (Cloud's unknown-field message plus the supported list), never a
silent 0-rows/all-rows evaluation or a silent key-order fallback.

`sprint` supports `=`, `!=`, `IN`, `NOT IN` (by id or name) and
`IS [NOT] EMPTY`, plus `openSprints()`, `futureSprints()` and
`closedSprints()` (those three are sprint-only; on any other field they
are HTTP 400). One simplification: membership tests read only the issue's
**current** sprint (the last of its sprint list). Real Cloud `sprint = N`
matches issues that have *ever* been in `N` — a historical query issuetap
does not answer.

CQL subset: `space`, `type=page|comment`, `lastModified >=`, `ORDER BY`
(`lastmodified asc|desc` only; anything else is HTTP 400).
Unsupported clauses are HTTP 400.

## Jira Software Agile 1.0

Base path: `/rest/agile/1.0` (both dialects). This is the surface gadak's
first-class sprints talk to — API compatibility, not a planning feature
(`docs/decisions/0002-agile-api-surface.md`). Boards are derived, one
scrum board per project, created lazily by the first board listing and
materialized in project-key order so ids do not depend on which filter
asked. Everything else under the prefix stays an honest 501.

| Area | Endpoints | Level | Scope |
| --- | --- | --- | --- |
| Boards | `GET /board` | Supported | `{maxResults,startAt,total,isLast,values}`. `projectKeyOrId` (key or numeric id) and `type` (`scrum` matches; anything else is an empty list, not an error). `location` carries `projectId`/`projectKey`/`name`. |
| Board sprints | `GET /board/{id}/sprint` | Supported | Creation order; `state=` takes comma-separated `future,active,closed` (lowercase; unknown token is HTTP 400). `isLast`/`total` paging. Unknown board is 404 with Jira Software's permission-or-existence message. |
| Sprint | `GET /sprint/{id}` | Supported | `state` lowercase; unset dates are omitted, not null. |
| Sprint issues | `GET /sprint/{id}/issue` | Supported | `{issues:[…]}` — every issue whose **current** sprint is `{id}`, same renderer as search. |
| Sprint create | `POST /sprint` | Supported | `name` + `originBoardId` required (HTTP 400 naming the field); optional `goal`, `startDate`, `endDate`. Created `future`, 201. |
| Sprint update | `POST/PUT /sprint/{id}` | Supported | Partial update of `name`/`goal`/`state`/`startDate`/`endDate`. `future→active` requires a start and end date after the merge (else HTTP 400) and stamps `activatedDate`; `active→closed` stamps `completeDate` and sweeps the sprint's incomplete issues (by `statusCategory.key`, never a status name) to the backlog while done issues keep the sprint; any other transition is HTTP 400 naming both states. Dates come from the store clock — the server has no wall time. |
| Sprint move | `POST /sprint/{id}/issue` | Supported | `{"issues":[KEY,…]}` → 204 empty. Max 50 keys (HTTP 400). Unknown key is 404 naming it in `errors`; nothing is half-applied. Closed sprint is HTTP 400. |
| Backlog move | `POST /backlog/issue` | Supported | Same body and cap; clears sprint membership wholesale. |

`GET /field` includes `customfield_10020` (Sprint) with
`schema.custom = com.pyxis.greenhopper.jira:gh-sprint` — the half gadak
discovers the field by. On the issue, `fields.customfield_10020` is
Cloud's object array of every sprint the issue has been in, oldest first
(current sprint last; `null` when never in one); unset dates inside the
objects render `null`. It is **not** writable through the issue API:
editmeta/createmeta exclude it and `PUT /issue` rejects it — sprint
membership changes only through the Agile routes above. Sprint moves and
sweeps append a `Sprint` changelog item (`fieldId` `customfield_10020`,
`from`/`to` are sprint ids, `fromString`/`toString` the names; backlog
moves `to` `""`).

## Data Center v2 (read path)

Base path: `{context}/rest/api/2` (context defaults to empty; set
`--context-path /jira`). Auth is Bearer PAT. Identities are
`username`/`userKey`. Issue bodies are wiki-markup strings. Search is
`POST /rest/api/2/search` with `startAt` / `maxResults` / `total`.
Confluence is `{context}/rest/api` with `body.storage` XHTML.

This is enough to develop a DC client. It is not a verified DC product.

## Unsupported (honest 501)

`GET /dashboard`, `GET /board` (under `/rest/api/{v}`, not the Agile API),
webhooks,
permissions, application-properties, group/member, JQL autocomplete,
expression eval, Confluence `/wiki/api/v2/pages`, `/wiki/rest/api/user/current`.

Agile subpaths beyond the table above — epics, board configuration, every
method the routes do not name (e.g. `DELETE /sprint/{id}`) — are 501, not
404.

A path after `/project/{key}` other than `versions` and `components` is an
unimplemented sub-resource (HTTP 501), not a missing project.
`GET /project/TAP/roles` must not 404 as `key 'TAP/roles'`.

## Lab API

`/healthz`, `/api/overview`, `/api/requests`, `/api/data`, `/api/diff`,
`/api/compatibility`, `/api/diagnostics`, `/api/fixtures/apply`,
`/api/fixtures/snapshot`, `/api/scenarios/run`.

Every response includes `X-Issuetap: 1`.
