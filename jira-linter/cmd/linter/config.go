package main

type JiraConfig struct {
	BaseURL  string
	ReadAuth string
}

type PRConfig struct {
	Number int
	Title  string
}

type Config struct {
	Jira JiraConfig
	PR   PRConfig

	// RepoPrivate is "true" when the repository of the pull request is
	// private (JL_REPO_PRIVATE). Any other value, unset included, is treated
	// as public.
	RepoPrivate string `envconfig:"REPO_PRIVATE"`

	GitHubToken      string `envconfig:"GITHUB_TOKEN"`
	GitHubRepository string `envconfig:"GITHUB_REPOSITORY"`
}
