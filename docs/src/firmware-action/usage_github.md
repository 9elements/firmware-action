# Github CI

You can use `firmware-action` as any other GitHub action. The action requires a configuration file (`config`) and target (`target`) to build, with additional options for artifact handling and caching to improve build times.

## Artifacts and Outputs

The action can automatically upload build artifacts when the `auto-artifact-upload` option is enabled (disabled by default). When enabled, the action provides the following outputs:

- `artifact-name`: Name of the uploaded artifact
- `artifact-id`: GitHub ID of the artifact (useful for REST API)
- `artifact-url`: Direct download URL for the artifact (requires GitHub login)
- `artifact-digest`: SHA-256 digest of the artifact

Internally, `firmware-action` uses the [actions/upload-artifact@v4](https://github.com/actions/upload-artifact)@v4 action to handle artifact uploads and [actions/download-artifact@v4](https://github.com/actions/download-artifact) to handle artifact downloads.

> [!TIP]
> You can use these outputs in subsequent steps:
> ~~~yaml
> {{#include ../firmware-action-example/.github/workflows/coreboot-example.yml:CorebootExample}}
> ~~~

You can configure artifact handling with these options:
- `artifact-if-no-files-found`: Behavior if no files are found ('warn', 'error', or 'ignore', default: 'warn')
- `artifact-compression-level`: Compression level for artifacts (0-9, default: '6')
- `artifact-overwrite`: Whether to overwrite existing artifacts with the same name (default: 'false')

## Build Caching

The action can cache build artifacts between runs to speed up builds, but this feature must be explicitly enabled with the `enable-cache` input (disabled by default).

When enabled, the cache is:
- Keyed by the config file contents and commit SHA
- Restored at the start of each run
- Saved after each run, even if the build fails

You can also use the `recursive` option to build a target with all its dependencies, and the `debug` option for increased verbosity when troubleshooting.

> [!TIP]
> You still might want to cache other files and directories as `firmware-action` caches only outputs and its temporary files.

## Artifact Downloading

When `auto-artifact-download` is enabled (disabled by default), the action automatically downloads all artifacts from the current workflow run. This feature is particularly useful in workflows with multiple jobs that depend on each other, as it can save a lot of copy-pasting between workflow steps.

> [!NOTE]
> Due to limitations in GitHub Actions, it's not possible for the action to download only relevant artifacts. When enabled, it downloads all artifacts from the current workflow run regardless of whether they're needed for the current build.

> [!WARNING]
> When using `auto-artifact-download`, be careful to avoid naming conflicts in the `output_dir` values across different targets. Since all artifacts are downloaded and merged into the same workspace, files with the same paths will overwrite each other.

> [!WARNING]
> At the time of writing, GitHub-hosted runners have only 14GB of disk space. If your artifacts are large and/or you have many matrix combinations, the workflow could run out of disk space. Monitor your disk usage when using this feature with large builds.

## Docker image pruning

When recursively building a target with multiple dependencies in single job, it is possible that the CI runner will run out of disk space. The option `prune` is there to delete the docker containers and their volumes after each module is built, and container is no longer needed.

## Free disk space

GitHub-hosted runners come with a lot of pre-installed software that firmware builds do not use. Set the option `free-disk-space` to `'true'` to delete the largest parts before the build:
- Android SDK
- .NET
- Haskell
- CodeQL

The option is disabled by default. It has an effect only on GitHub-hosted Linux runners, and not in jobs with `container:`. On other runners it prints a notice and does nothing, so that it does not delete software on your machine.

The option deletes these directories with all their content. If an earlier step of your job installs .NET, Haskell or CodeQL, move that step after `firmware-action`.

The other tools in the tool cache and the swap file stay. The log shows the free disk space before and after the clean-up.

## Complete Configuration Example

For a complete example with all options:

> [!TIP]
> ~~~yaml
> {{#include ../firmware-action-example/.github/workflows/linuxboot-example.yml:AllFeatures}}
> ~~~

## Parametric builds with environment variables

To take advantage of matrix builds in GitHub, it is possible to use environment variables inside the JSON configuration file.

> [!TIP]
> For example let's make `RELEASE_TYPE` environment variable which will hold either `DEBUG` or `RELEASE`.
>
> JSON would look like this:
> ~~~json
> {
>   "u-root": {
>     "uroot-example-${RELEASE_TYPE}": {
>       ...
>       "output_dir": "output-linuxboot-uroot-${RELEASE_TYPE}/",
>       ...
>     }
>   }
> }
> ~~~
>
> YAML would look like this:
> ~~~yaml
> {{#include ../firmware-action-example/.github/workflows/linuxboot-example-separate-jobs.yml:Parametric}}
> ~~~
