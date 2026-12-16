package cli

func planRoutingArgs(args []string) []string {
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--debug" || arg == "--json" || arg == "--llm" {
			continue
		}
		filtered = append(filtered, arg)
	}
	return filtered
}
