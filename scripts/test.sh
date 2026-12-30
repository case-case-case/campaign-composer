#!/bin/sh
# Runs the tests in Docker and says at the end what passed (DECISIONS.md, entry 29):
#
#   sh scripts/test.sh        all of them, one part after the other
#   sh scripts/test.sh go     one part: go, web or e2e
#
# For go alone, PKG and RUN in the environment choose packages and tests. Every
# run has Compose projects of its own, so it can't disturb the app or another run.
# It removes its containers, networks and images at the end. What stays makes the
# next run fast: the downloaded images, Docker's build cache, and two volumes with
# Go's modules and builds.
set -u
cd "$(dirname "$0")/.." || exit 1

parts=${1:-go web e2e}
case $parts in
go | web | e2e | 'go web e2e') ;;
*) echo "usage: sh scripts/test.sh [go|web|e2e]" >&2 && exit 2 ;;
esac

name=campaign-test-$(date +%H%M%S)-$$
running=
broken=
summary=
status=0
started=$(date +%s)

# The browser test must never use a real key. This made-up one takes the place of
# one in the shell and in .env, and compose.e2e.yaml has to keep it from the api:
# if it doesn't, the page doesn't say "Mock LLM", and the test fails.
export ANTHROPIC_API_KEY=made-up-by-scripts-test-sh

# Docker Compose for one part. .env holds settings for the app, so it is left out.
compose_for() {
	files='-f compose.test.yaml'
	[ "$1" != e2e ] || files='-f compose.yaml -f compose.e2e.yaml'
	compose="docker compose --env-file /dev/null -p $name-$1 $files"
}

# start <part> <arguments>: in the background, to be followed by wait. While a
# command runs in the foreground, the shell doesn't answer a signal.
start() {
	compose_for "$1"
	shift
	$compose "$@" &
	running="$running $!"
}

remove() {
	compose_for "$1"
	$compose down --volumes --remove-orphans --rmi local --timeout 1 >/dev/null 2>&1
}

# Another Ctrl-C stops a removal that has begun, so it is tried again.
remove_all() {
	for part in $parts; do
		tries=1
		until remove "$part"; do
			if [ "$tries" = 6 ]; then
				echo "Something may be left. To remove it:" >&2
				echo "  $compose down --volumes --remove-orphans --rmi local" >&2
				break
			fi
			tries=$((tries + 1))
		done
	done
}

# Also after Ctrl-C and when the terminal is closed.
finish() {
	status=$?
	trap - EXIT
	trap '' INT TERM HUP PIPE
	# shellcheck disable=SC2086 # several numbers
	[ -z "$running" ] || kill $running 2>/dev/null
	if [ "$status" -ge 128 ]; then
		printf '\nStopping, and removing what this run has started.\n'
		# Before the wait: in a terminal the docker command keeps that signal to
		# itself, and "go test" ends only when its container is removed.
		remove_all
	fi
	wait
	remove_all # what was just being created
	rm -rf "$tmp"
	exit "$status"
}

stop() {
	echo "$1" >&2
	exit 1
}

# ------------------------------------------------------------- what is needed

command -v docker >/dev/null 2>&1 ||
	stop "The tests run in Docker, and there is no docker command on this computer."
echo "Asking Docker for its version."
docker version --format '{{.Server.Version}}' >/dev/null 2>&1 ||
	stop "Docker doesn't answer: start it, or check that you may use it, and try again."
version=$(docker compose version --short 2>/dev/null)
number=$(echo "$version" | sed -n 's/^v*\([0-9]*\)\.\([0-9]*\)\.\([0-9]*\).*/\1 * 1000000 + \2 * 1000 + \3/p')
[ "$((${number:-0}))" -ge 2024004 ] ||
	stop "The tests need Docker Compose 2.24.4 or newer, and this computer has ${version:-none}."

# -------------------------------------------------------- images, all together

tmp=$(mktemp -d "${TMPDIR:-/tmp}/campaign-test.XXXXXX") || exit 1
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP
trap 'exit 141' PIPE

# Both parts need them: some versions of Compose look for every volume of the file.
create_volumes() {
	docker volume create campaign-composer-test_go-mod &&
		docker volume create campaign-composer-test_go-build
}

prepare_go() {
	create_volumes && start go pull --quiet --policy missing test-db go-test
}

prepare_web() {
	create_volumes && start web build web-test
}

prepare_e2e() {
	image=$(sed -n 's/^FROM .*playwright:v\([0-9.]*\).*/\1/p' e2e/Dockerfile)
	package=$(sed -n 's/.*"@playwright\/test": "\(.*\)".*/\1/p' e2e/package.json)
	if [ "$image" != "$package" ]; then
		echo "Playwright is $image in e2e/Dockerfile and $package in e2e/package.json. The two must be the same."
		return 1
	fi
	start e2e build setup browser
}

echo "Preparing the images. The first time, this downloads a lot and takes several minutes."
for part in $parts; do
	if "prepare_$part" >"$tmp/$part" 2>&1; then
		eval "pid_$part=$!"
	else
		broken="$broken $part"
	fi
done
for part in $parts; do
	eval "pid=\${pid_$part-}"
	[ -z "$pid" ] || wait "$pid" || broken="$broken $part"
done
running=

# ------------------------------------------- the tests, one part after the other

go_tests() {
	[ "$parts" = go ] || { PKG= && RUN=; }
	echo "Compiling first. Without a cache this takes a few minutes."
	set -f
	# shellcheck disable=SC2086 # PKG can be several packages
	start go --progress quiet run --rm -T go-test ${PKG:-./...} ${RUN:+-run "$RUN"}
	set +f
	wait $!
}

web_tests() {
	start web --progress quiet run --rm -T web-test
	wait $!
}

browser_test() {
	start e2e up --wait api worker >"$tmp/up" 2>&1
	if wait $!; then
		start e2e --progress quiet run -T --name "$name-browser" browser
		wait $! && return
	else
		tail -n 40 "$tmp/up"
	fi
	printf '\nThe last lines of the services:\n'
	$compose logs --no-color --tail 20 postgres setup api worker mock-provider
	results=e2e/results/$(date +%Y%m%d)-${name#campaign-test-}
	mkdir -p "$results"
	if docker cp "$name-browser:/tmp/results/." "$results" >/dev/null 2>&1; then
		printf '\nTrace and screenshot: %s\n' "$results"
	else
		rmdir "$results"
	fi
	return 1
}

test_part() { # <part> <name> <function>
	case " $parts " in *" $1 "*) ;; *) return ;; esac
	printf '\n== %s\n' "$2"
	began=$(date +%s)
	result=passed
	case " $broken " in
	*" $1 "*)
		tail -n 60 "$tmp/$1"
		result='FAILED, because its image could not be prepared'
		;;
	*) "$3" || result=FAILED ;;
	esac
	running=
	remove "$1"
	[ "$result" = passed ] || status=1
	note "$2" "$(($(date +%s) - began))" "$result"
}

note() { # <name> <seconds> <result>
	summary="$summary$(printf '  %-13s %4d s  %s' "$1" "$2" "$3")
"
}

note Images "$(($(date +%s) - started))" "$([ -z "$broken" ] && echo ready || echo 'not all of them')"
test_part go 'Go tests' go_tests
test_part web 'Web tests' web_tests
test_part e2e 'Browser test' browser_test

printf '\n%s' "$summary"
if [ "$status" != 0 ]; then
	echo "NOT everything passed. The output of each part is above."
elif [ "$parts" = 'go web e2e' ]; then
	echo "Everything passed."
fi
exit "$status"
