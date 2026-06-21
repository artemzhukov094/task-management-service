package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"task-management-service/internal/domain"
)

type fakeUserRepository struct {
	created domain.User
	user    domain.User
	err     error
}

func (f *fakeUserRepository) CreateUser(_ context.Context, email, hash, name string) (domain.User, error) {
	f.created = domain.User{ID: 1, Email: email, PasswordHash: hash, Name: name}
	return f.created, f.err
}

func (f *fakeUserRepository) UserByEmail(_ context.Context, _ string) (domain.User, error) {
	return f.user, f.err
}

func TestAuthParse(t *testing.T) {
	const secret = "local-dev-secret"
	auth := &Auth{secret: []byte(secret)}
	claims := jwt.RegisteredClaims{
		Subject:   strconv.FormatInt(42, 10),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	userID, err := auth.Parse(token)
	if err != nil || userID != 42 {
		t.Fatalf("Parse() = %d, %v; want 42, nil", userID, err)
	}
}

func TestAuthParseRejectsInvalidToken(t *testing.T) {
	auth := &Auth{secret: []byte("local-dev-secret")}
	if _, err := auth.Parse("not-a-token"); err == nil {
		t.Fatal("expected invalid token to be rejected")
	}
}

func TestAuthRegisterNormalizesAndHashes(t *testing.T) {
	repo := &fakeUserRepository{}
	auth := NewAuth(repo, "local-dev-secret", time.Hour)
	user, err := auth.Register(context.Background(), "  USER@Example.COM ", "password123", "  User  ")
	if err != nil {
		t.Fatal(err)
	}
	if user.Email != "user@example.com" || user.Name != "User" {
		t.Fatalf("unexpected normalized user: %+v", user)
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte("password123")) != nil {
		t.Fatal("password was not hashed with bcrypt")
	}
}

func TestAuthRegisterValidation(t *testing.T) {
	auth := NewAuth(&fakeUserRepository{}, "local-dev-secret", time.Hour)
	for _, test := range []struct{ email, password, name string }{
		{"invalid", "password123", "User"},
		{"user@example.com", "short", "User"},
		{"user@example.com", "password123", " "},
		{strings.Repeat("a", 250) + "@example.com", "password123", "User"},
		{"user@example.com", "password123", strings.Repeat("n", 121)},
	} {
		if _, err := auth.Register(context.Background(), test.email, test.password, test.name); err == nil {
			t.Fatalf("expected validation error for %+v", test)
		}
	}
}

func TestAuthLogin(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	repo := &fakeUserRepository{user: domain.User{ID: 7, Email: "user@example.com", PasswordHash: string(hash)}}
	auth := NewAuth(repo, "local-dev-secret", time.Hour)
	token, user, err := auth.Login(context.Background(), " USER@example.com ", "password123")
	if err != nil || token == "" || user.ID != 7 {
		t.Fatalf("Login() = %q, %+v, %v", token, user, err)
	}
	if id, err := auth.Parse(token); err != nil || id != 7 {
		t.Fatalf("Parse(Login token) = %d, %v", id, err)
	}
}

func TestAuthLoginRejectsCredentials(t *testing.T) {
	repo := &fakeUserRepository{err: errors.New("not found")}
	auth := NewAuth(repo, "local-dev-secret", time.Hour)
	if _, _, err := auth.Login(context.Background(), "user@example.com", "password123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
}
