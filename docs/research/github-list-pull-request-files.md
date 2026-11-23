# GitHub: List pull request files

[`GET /repos/{owner}/{repo}/pulls/{pull_number}/files`](https://docs.github.com/en/rest/pulls/pulls#list-pull-requests-files) returns a JSON array of files changed in a pull request.

- **Authentication:** A GitHub App installation access token needs repository **Pull requests: read** permission. Public resources can also be requested without authentication.
- **Pagination:** `per_page` defaults to 30 and accepts up to 100; `page` defaults to 1. Follow the [`Link` header's `rel="next"`](https://docs.github.com/en/rest/using-the-rest-api/using-pagination-in-the-rest-api#using-link-headers) until no next page remains.
- **Limit:** GitHub returns at most **3,000 files** for a pull request, across all pages.
- **File data:** Entries include `filename`, `status`, `additions`, `deletions`, and `changes`. `previous_filename` and `patch` are optional; handle a missing patch explicitly. See the [response schema](https://github.com/github/rest-api-description/blob/bbd57e64767616df3b37792a1186166334043761/descriptions/api.github.com/api.github.com.2022-11-28.json#L165414-L165488).

Example:

```sh
curl -L \
  -H "Accept: application/vnd.github+json" \
  -H "Authorization: Bearer $GITHUB_TOKEN" \
  'https://api.github.com/repos/OWNER/REPO/pulls/42/files?per_page=100'
```

Example response (`200 OK`, abbreviated):

```json
[
  {
    "sha": "abc123",
    "filename": "src/example.go",
    "status": "modified",
    "additions": 1,
    "deletions": 1,
    "changes": 2,
    "patch": "@@ -1 +1 @@\n-old line\n+new line"
  }
]
```

`patch` can be absent; renamed files can also include `previous_filename`.

For large PRs, process each page before fetching the next rather than keeping the full response in memory. The 3,000-file cap and optional patches mean this endpoint alone cannot guarantee a complete patch for every PR.
