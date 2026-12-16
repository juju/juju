load("status.star", "other_file_func")

def init():
    juju.observe("config_changed", on_config_changed)
    juju.observe("relation_created", on_relation_created)
    juju.observe("relation_joined", on_relation_joined)
    juju.observe("relation_changed", on_relation_changed)
    juju.observe("relation_departed", on_relation_departed)
    juju.observe("relation_broken", on_relation_broken)

def on_config_changed(event):
    print("config changed")
    other_file_func()

    app = juju.app()
    config = juju.config()
    token = config['token'] if 'token' in config else 'not set'
    juju.set_status('app %s: token is %s' % (app.name, token))

def on_relation_created(event):
    print("relation created")
    juju.set_status("relation created", kind="active")

def on_relation_joined(event):
    print("relation joined")
    juju.set_status("relation joined", kind="active")

def on_relation_changed(event):
    print("relation changed")
    juju.set_status("relation changed", kind="active")

def on_relation_departed(event):
    print("relation departed")
    juju.set_status("relation departed", kind="active")

def on_relation_broken(event):
    print("relation broken")
    juju.set_status("relation broken", kind="active")
