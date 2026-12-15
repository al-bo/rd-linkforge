package auth

import "errors"

var ErrEmailTaken = errors.New("auth: email already taken")
var ErrUserNotFound = errors.New("auth: user not found")
var ErrInvalidEmail = errors.New("auth: invalid email")
var ErrInvalidPassword = errors.New("auth: invalid password")
var ErrInvalidCredentials = errors.New("auth: invalid credentials")
var ErrInvalidToken = errors.New("auth: invalid token")
var ErrInvalidTokenConfig = errors.New("auth: invalid token config")
