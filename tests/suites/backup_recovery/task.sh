test_backup_recovery() {
	if [ "$(skip 'test_backup_recovery')" ]; then
		echo "==> TEST SKIPPED: backup recovery tests"
		return
	fi

	set_verbosity

	echo "==> Checking for dependencies"
	check_dependencies juju

	case "${BOOTSTRAP_PROVIDER:-}" in
	"lxd")
		check_dependencies lxc
		test_recovery_lxd
		;;
	"k8s")
		test_recovery_k8s
		;;
	*)
		echo "==> TEST SKIPPED: backup recovery tests run on lxd or k8s only"
		return
		;;
	esac
}
