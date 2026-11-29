package auth

import "errors"

var ErrEmailTaken = errors.New("auth: email already taken")
var ErrUserNotFound = errors.New("auth: user not found")
