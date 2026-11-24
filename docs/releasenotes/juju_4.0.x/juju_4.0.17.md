(juju4017)=
# Juju 4.0.17

This is a security release for Juju 4.0, which includes fixes for macaroon
authentication and cloud credential permissions.
We recommend that all users running Juju 4.0 upgrade to this release as soon
as possible.

```{warning}
Upgrading to this release will log out all users, including the `admin` user
and any other controller administrators. All users will need to log in again.

Before upgrading, operators must ensure they know or can retrieve the password
for an administrator account. If the `admin` password has not been set or is not
known, set it with `juju change-user-password -c <controller> admin` while still
logged in, before upgrading. Without access to an administrator password,
operators could be locked out of the controller after the upgrade.

See more: {ref}`command-juju-change-user-password`
```

## 🛠️ Fixes

### 🔐 Macaroon authentication

This release separates user login macaroons from cross-model relation macaroons,
preventing cross-model relation macaroons from being used to log in as a user.
Existing user login macaroons will no longer be valid after the upgrade.

### ☁️ Cloud credential permissions

This release adds a cloud credential ownership check when creating a model.
Users without controller administrator permissions can no longer create models
using another user's cloud credentials.
