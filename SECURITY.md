# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security problem. Use GitHub's private vulnerability
reporting: open the repository's Security tab and choose "Report a vulnerability". Include the
version, your OS, steps to reproduce and the impact you see.

You can expect an acknowledgement within a few days. We will work with you on a fix and agree a
disclosure date before anything is made public.

## Supported versions

Only the latest release receives security fixes.

## Important: recording runs user code

go-anything records behavior by executing the program you point it at, using the real language
runtime on your machine. That code runs with your privileges. Treat it like running the program
yourself: only record code you trust, and use a container or a throwaway user for anything
unfamiliar. Bugs that stem from running untrusted code you chose to record are not vulnerabilities
in go-anything, but flaws that let a recording escape its intended working directory or leak
secrets into output are, and we want to hear about them.
