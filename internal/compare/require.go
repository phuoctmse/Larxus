package compare

import "slices"

func CheckNames() []string {
	return []string{
		checkStart, checkPlacement, checkRecreate, checkOldData, checkHealth, checkPorts, checkUser, checkShutdown,
	}
}

func (r Report) Skipped(asked []string) []string {
	var names []string

	for _, check := range r.Checks {
		if check.Status == Skip && slices.Contains(asked, check.Name) {
			names = append(names, check.Name)
		}
	}

	return names
}
