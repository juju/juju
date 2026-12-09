run_api_imports() {
	allowed=$(cat .github/api-client-allowed-list.txt)
	for dir in ./api/client/* ./api/base/*; do
		if [[ ! -d $dir ]]; then
			continue
		fi
		if [[ $dir =~ "api/base/testing" ]]; then
			continue
		fi
		if [[ $dir =~ "api/base/mocks" ]]; then
			continue
		fi

		got=$(go run ./scripts/import-inspector "$dir" 2>/dev/null | yq -r ".[]")
		python3 tests/suites/static_analysis/lint_go.py -a "${allowed}" -g "${got}" || (echo "Error: API Client import failure in $dir" && exit 1)
	done
}

run_domain_imports() {
	dirs=$(find ./domain -mindepth 1 -maxdepth 4 -type d | grep -E "/service$|/state$" | awk '{split($0,a,"/"); print "./"a[2]"/"a[3]}' | sort -u)
	for dir in $dirs; do
		echo "Checking $dir"

		if [[ -d "$dir/service" ]]; then
			# Service domain packages should not import state domain packages.
			got=$(go run ./scripts/import-inspector "$dir/service" 2>/dev/null | yq -r ".[]")
			disallowed="github.com/juju/juju/${dir#*/}/state"
			python3 tests/suites/static_analysis/lint_go.py -d "${disallowed}" -g "${got}" || (echo "Error: domain service imports it's state pkg $dir" && exit 1)
		fi

		if [[ -d "$dir/state" ]]; then
			# State domain packages should not import service domain packages.
			got=$(go run ./scripts/import-inspector "$dir/state" 2>/dev/null | yq -r ".[]")
			disallowed="github.com/juju/juju/${dir#*/}/service"
			python3 tests/suites/static_analysis/lint_go.py -d "${disallowed}" -g "${got}" || (echo "Error: domain state imports it's service pkg $dir" && exit 1)
		fi

		if [[ -d "$dir/state/controller" ]]; then
			# State domain packages should not import service domain packages.
			got=$(go run ./scripts/import-inspector "$dir/state/controller" 2>/dev/null | yq -r ".[]")
			disallowed="github.com/juju/juju/${dir#*/}/service"
			python3 tests/suites/static_analysis/lint_go.py -d "${disallowed}" -g "${got}" || (echo "Error: domain state/controller imports it's service pkg $dir" && exit 1)
		fi

		if [[ -d "$dir/state/model" ]]; then
			# State domain packages should not import service domain packages.
			got=$(go run ./scripts/import-inspector "$dir/state/model" 2>/dev/null | yq -r ".[]")
			disallowed="github.com/juju/juju/${dir#*/}/service"
			python3 tests/suites/static_analysis/lint_go.py -d "${disallowed}" -g "${got}" || (echo "Error: domain state/model imports it's service pkg $dir" && exit 1)
		fi
	done
}

run_juju_errors_imports() {
	pkgs=("domain")

	for pkg in "${pkgs[@]}"; do
		dirs=$(find ${pkg} -mindepth 1 -maxdepth 10 -type d | sort -u)
		for dir in $dirs; do
			echo "Checking $dir"
			imports=$(go list -json -e -test "./${dir}" 2>/dev/null | yq -p=json -r ".Imports // [] | .[]")
			disallowed="github.com/juju/errors"
			python3 tests/suites/static_analysis/lint_go.py -d "${disallowed}" -g "${imports}" || (echo "Error: pkg $dir contains juju/errors imports" && exit 1)
		done
	done
}

run_context_background() {
	pkgs=("domain")

	for pkg in "${pkgs[@]}"; do
		dirs=$(find ${pkg} -mindepth 1 -maxdepth 10 -type d | sort -u)
		files=$(find ${dirs} -type f -name "*_test.go")
		for file in $files; do
			grep "context.Background()" "$file" && (echo "Error: pkg $file contains context.Background()" && exit 1)
		done
	done

	echo "done"
}

run_go() {
	VER=$(golangci-lint --version | tr -s ' ' | cut -d ' ' -f 4 | cut -d '.' -f 1,2)
	if [[ ${VER} != "2.14" ]]; then
		(echo >&2 -e "\nError: golangci-lint version ${VER} does not match 2.14+. Please upgrade/downgrade to the right version.")
		exit 1
	fi
	OUT=$(golangci-lint run -c .golangci.yml 2>&1 | sed '/0 issues./d')
	if [[ -n ${OUT} ]]; then
		(echo >&2 "\\nError: linter has issues:\\n\\n${OUT}")
		exit 1
	fi
}

run_go_tidy() {
	CUR_SHA=$(git show HEAD:go.sum | shasum -a 1 | awk '{ print $1 }')
	go mod tidy 2>&1
	NEW_SHA=$(cat go.sum | shasum -a 1 | awk '{ print $1 }')
	if [[ ${CUR_SHA} != "${NEW_SHA}" ]]; then
		git diff >&2
		(echo >&2 -e "\\nError: go mod sum is out of sync. Run 'go mod tidy' and commit source.")
		exit 1
	fi
}

run_go_fanout() {
	# Ensure that the following binaries don't import each other, or are not
	# imported by any other package outside of their own package.
	for cmd in "containeragent" "jujuc" "jujuagentd"; do
		LIST=$(find . -type f -name "*.go" | sort -u | xargs grep -EH "github\.com\/juju\/juju\/cmd\/$cmd(\/|\")" | grep -v "^./cmd/$cmd" | grep -v "scripts/engine-dag")
		if [[ -n ${LIST} ]]; then
			(echo >&2 -e "\\nError: $cmd binary is being used outside of it's package. Refactor the following list:\\n\\n${LIST}")
			exit 1
		fi
	done

	# Ensure the following packages aren't used outside of the cmd directory.
	# The guard intentionally checks a single package; the loop is kept for
	# symmetry with the multi-package guard above.
	# shellcheck disable=SC2043
	for pkg in "modelcmd"; do
		LIST=$(find . -type f -name "*.go" | sort -u | xargs grep -EH "github\.com\/juju\/juju\/cmd\/$pkg(\/|\")" | grep -v "^./cmd")
		if [[ -n ${LIST} ]]; then
			(echo >&2 -e "\\nError: $pkg package can not be used outside of the cmd package. Refactor the following list:\\n\\n${LIST}")
			exit 1
		fi
	done
}

run_go_txncheck() {
	go run ./scripts/txncheck/main.go "$PWD" 2>&1
}

run_go_sqlplaceholdercheck() {
	go run ./scripts/sqlplaceholdercheck "$PWD" 2>&1
}

join() {
	local IFS="$1"
	shift
	echo "$*"
}

run_govulncheck() {
	ignore=(
		# false positive vulnerabilities in github.com/canonical/lxd. These are
		# resolved in lxd-5.21.4.
		#
		# https://pkg.go.dev/vuln/GO-2025-3999
		# https://pkg.go.dev/vuln/GO-2025-4003
		"GO-2025-3999"
		"GO-2025-4003"
		# The vulnerability is in github.com/canonical/lxd. This is resolved in
		# the yet to be released lxd-5.21.5.
		#
		# https://pkg.go.dev/vuln/GO-2025-4121
		"GO-2025-4121"
		# LXD daemon vulnerability not client
		# https://pkg.go.dev/vuln/GO-2026-4595
		"GO-2026-4595"
		# LXD daemon vulnerability not client
		# https://pkg.go.dev/vuln/GO-2026-5306
		"GO-2026-5306"
	)
	ignoreMatcher=$(join "|" "${ignore[@]}")

	echo "Ignoring vulnerabilities: ${ignoreMatcher}"

	allVulns=$(govulncheck -format openvex "github.com/juju/juju/...")
	filteredVulns=$(echo ${allVulns} | yq -r '.statements[] | select(.status == "affected") | .vulnerability.name' | grep -vE "${ignoreMatcher}")

	if [[ -n ${filteredVulns} ]]; then
		(echo >&2 -e "\\nError: govulncheck has issues:\\n\\n${filteredVulns}")
		exit 1
	fi
}

test_static_analysis_go() {
	if [ "$(skip 'test_static_analysis_go')" ]; then
		echo "==> TEST SKIPPED: static go analysis"
		return
	fi

	(
		set_verbosity

		cd .. || exit

		run "run_juju_errors_imports"
		run "run_api_imports"
		run "run_domain_imports"
		run "run_context_background"

		run_linter "run_go"
		run_linter "run_go_tidy"
		run_linter "run_go_fanout"
		run_linter "run_go_txncheck"
		run_linter "run_go_sqlplaceholdercheck"

		# govulncheck static analysis
		if which govulncheck >/dev/null 2>&1; then
			run_linter "run_govulncheck"
		else
			echo "govulncheck not found, govulncheck static analysis disabled"
		fi
	)
}
