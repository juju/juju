test_development_go_tool_failures() {
	if [ "$(skip 'test_development_go_tool_failures')" ]; then
		echo "==> TEST SKIPPED: development Go tool failures"
		return
	fi

	(
		set -o pipefail

		go() {
			case "$1 $2 $3" in
			"tool golangci-lint --version")
				echo "golangci-lint has version 2.14.0"
				;;
			"tool golangci-lint run")
				return 1
				;;
			"tool govulncheck -format")
				case "${scanner_result}" in
				failure) return 1 ;;
				ignored) echo '{"statements":[{"status":"affected","vulnerability":{"name":"GO-2025-3999"}}]}' ;;
				affected) echo '{"statements":[{"status":"affected","vulnerability":{"name":"GO-2099-9999"}}]}' ;;
				esac
				;;
			*) return 1 ;;
			esac
		}

		if (run_go) >/dev/null 2>&1; then
			echo "golangci-lint failure was ignored" >&2
			exit 1
		fi

		scanner_result=failure
		if (run_govulncheck) >/dev/null 2>&1; then
			echo "govulncheck failure was ignored" >&2
			exit 1
		fi
		scanner_result=ignored
		(run_govulncheck) >/dev/null || exit 1
		scanner_result=affected
		if (run_govulncheck) >/dev/null 2>&1; then
			echo "affected vulnerability was ignored" >&2
			exit 1
		fi
	)
}
