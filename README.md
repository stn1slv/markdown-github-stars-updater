<p align="center">
  <img src="assets/banner.png" alt="markdown-github-stars-updater: current star counts for GitHub links" width="800">
</p>

A command-line tool that finds links to GitHub repositories in a Markdown or AsciiDoc file and adds the current star count to each link title.

## Example

Before:

>- [APITree](https://www.apitree.com/) - A tool for managing and sharing API specifications, with version control, API testing automation, and integration with popular API tools.
>- [DapperDox](https://github.com/DapperDox/dapperdox) - An open-source API documentation generator and server for OpenAPI/Swagger specifications, with customizable documentation, automated updates, and easy sharing.
>- [OpenAPI Explorer](https://github.com/Rhosys/openapi-explorer) - A tool for generating user interfaces from OpenAPI specifications, making it easier for software engineers to visualize and interact with APIs.
>- [RapiDoc](https://github.com/rapi-doc/RapiDoc) - A tool that generates customizable, interactive API documentation from OpenAPI Specification, with a range of design options.
>- [Redoc](https://github.com/Redocly/redoc) - An open-source tool for generating documentation from OpenAPI (fka Swagger) definitions, with customizable themes, language support, and branding.

After:

>- [APITree](https://www.apitree.com/) - A tool for managing and sharing API specifications, with version control, API testing automation, and integration with popular API tools.
>- [DapperDox (⭐377)](https://github.com/DapperDox/dapperdox) - An open-source API documentation generator and server for OpenAPI/Swagger specifications, with customizable documentation, automated updates, and easy sharing.
>- [OpenAPI Explorer (⭐213)](https://github.com/Rhosys/openapi-explorer) - A tool for generating user interfaces from OpenAPI specifications, making it easier for software engineers to visualize and interact with APIs.
>- [RapiDoc (⭐1.3k)](https://github.com/rapi-doc/RapiDoc) - A tool that generates customizable, interactive API documentation from OpenAPI Specification, with a range of design options.
>- [Redoc (⭐20k)](https://github.com/Redocly/redoc) - An open-source tool for generating documentation from OpenAPI (fka Swagger) definitions, with customizable themes, language support, and branding.

## Install

Download the file for your system from [the latest release](https://github.com/stn1slv/markdown-github-stars-updater/releases/latest) and rename it to `markdown-github-stars-updater`, or build the tool with [Go](https://go.dev/dl/):

```sh
git clone https://github.com/stn1slv/markdown-github-stars-updater.git
cd markdown-github-stars-updater
go build -o markdown-github-stars-updater
```

## Usage

Set the `GITHUB_TOKEN` environment variable to a personal access token with read-only permissions, then run the tool on one file:

```sh
export GITHUB_TOKEN=<your token>
./markdown-github-stars-updater [flags] path/to/your/file.md
```

The supported extensions are `.md`, `.markdown`, `.adoc` and `.asciidoc`. Run the tool separately for each file. The requests count against GitHub's rate limits.

| Flag | Description |
| --- | --- |
| `-out` | Write the output to the specified file instead of overwriting the input. |
| `-dry-run` | Print the updated content to stdout without changing any files. |
| `-version` | Print the version and exit. |

The tool prints a warning to stderr for each repository that is archived or has moved to another address. It does not change these links, apart from the star count.

Links are found with regular expressions, and only links to `github.com` are updated.

### Star count format

| Stars | Format | Example |
| --- | --- | --- |
| Less than 1,000 | Exact number | ⭐35 |
| 1,000 to 9,999 | Thousands with one decimal, rounded down | ⭐1.1k for 1,100 stars |
| 10,000 or more | Whole thousands, rounded down | ⭐10k for 10,000 stars |

### AsciiDoc

The tool supports two link formats:

- Macro style: `link:https://github.com/owner/repo[Title]`
- Inline style: `https://github.com/owner/repo[Title]`

Both are written as `link:https://github.com/owner/repo[Title (⭐1.2k)]`.

### GitHub Actions

See [the workflow](https://github.com/stn1slv/awesome-integration/blob/main/.github/workflows/github-stars.yml) that updates the awesome-integration list.

## License

This project is licensed under the MIT License. See [LICENSE](LICENSE) for more information.
