package main

// cloneSSHCommand never prompts (BatchMode) and records an unknown host key on
// first contact; the user's ~/.ssh/config, keys and known_hosts apply because
// HOME is the user's home and the clone already runs as that user.
const cloneSSHCommand = "ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o ConnectTimeout=30"

// cloneCommand is the fixed git invocation for clone-as and clone-project-as:
// hooks, system and global config are disabled and only the https and ssh
// transports are allowed. Project clones keep full history so users can push.
func cloneCommand(gitPath, home, url, base string, shallow bool) (argv, env []string) {
	env = []string{
		"HOME=" + home, "PATH=/usr/bin:/bin", "GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=https:ssh",
		"GIT_SSH_COMMAND=" + cloneSSHCommand,
	}
	argv = []string{gitPath, "-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never",
		"-c", "protocol.https.allow=always", "-c", "protocol.ssh.allow=always", "clone"}
	if shallow {
		argv = append(argv, "--depth", "1")
	}
	argv = append(argv, "--no-recurse-submodules", "--", url, base)
	return argv, env
}
