package commands

func useCommand() Definition {
	return Definition{
		Name:        "use",
		Description: "Use one or more installed skills for a request (comma-separated names)",
		Usage:       "/use <skill> [message]",
	}
}
