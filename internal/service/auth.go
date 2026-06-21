package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"task-management-service/internal/domain"
)

var ErrInvalidCredentials = errors.New("invalid credentials")

type UserRepository interface {
	CreateUser(context.Context, string, string, string) (domain.User, error)
	UserByEmail(context.Context, string) (domain.User, error)
}

type Auth struct {
	repo   UserRepository
	secret []byte
	ttl    time.Duration
}

func NewAuth(repo UserRepository, secret string, ttl time.Duration) *Auth {
	return &Auth{repo: repo, secret: []byte(secret), ttl: ttl}
}

func (a *Auth) Register(ctx context.Context, email, password, name string) (domain.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || utf8.RuneCountInString(email) > 255 || len(password) < 8 || name == "" || utf8.RuneCountInString(name) > 120 {
		return domain.User{}, errors.New("name, valid email and password of at least 8 characters are required")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return domain.User{}, err
	}
	return a.repo.CreateUser(ctx, email, string(hash), name)
}

func (a *Auth) Login(ctx context.Context, email, password string) (string, domain.User, error) {
	user, err := a.repo.UserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return "", domain.User{}, ErrInvalidCredentials
	}
	now := time.Now()
	claims := jwt.RegisteredClaims{Subject: strconv.FormatInt(user.ID, 10), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(a.ttl))}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.secret)
	return token, user, err
}

func (a *Auth) Parse(tokenString string) (int64, error) {
	token, err := jwt.ParseWithClaims(tokenString, &jwt.RegisteredClaims{}, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, ErrInvalidCredentials
		}
		return a.secret, nil
	})
	if err != nil || !token.Valid {
		return 0, ErrInvalidCredentials
	}
	claims, ok := token.Claims.(*jwt.RegisteredClaims)
	if !ok {
		return 0, ErrInvalidCredentials
	}
	return strconv.ParseInt(claims.Subject, 10, 64)
}
