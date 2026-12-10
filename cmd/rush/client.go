package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"dropzone/internal/models"
)

type apiClient struct {
	base string
	http *http.Client
}

// Une seule instance http.Client, partageable entre les goroutines.
func newClient(base string, workers int) *apiClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = workers * 2
	transport.MaxIdleConnsPerHost = workers
	transport.MaxConnsPerHost = workers
	return &apiClient{base: base, http: &http.Client{Transport: transport, Timeout: 60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *apiClient) request(ctx context.Context, method, path, token string, input, output any) (int, error) {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	const maxBody = 1 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return res.StatusCode, err
	}
	if len(data) > maxBody {
		return res.StatusCode, fmt.Errorf("réponse trop volumineuse")
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 && output != nil {
		if err = json.Unmarshal(data, output); err != nil {
			return res.StatusCode, fmt.Errorf("JSON %s : %w", path, err)
		}
	}
	return res.StatusCode, nil
}

func (c *apiClient) expect(ctx context.Context, method, path, token string, input, output any, want int) error {
	code, err := c.request(ctx, method, path, token, input, output)
	if err != nil {
		return fmt.Errorf("%s %s : %w", method, path, err)
	}
	if code != want {
		return fmt.Errorf("%s %s : HTTP %d (attendu %d)", method, path, code, want)
	}
	return nil
}

type account struct {
	ID    int64
	Token string
}

func (c *apiClient) login(ctx context.Context, email, password string) (string, error) {
	var res struct {
		Token string `json:"token"`
	}
	err := c.expect(ctx, http.MethodPost, "/auth/login", "", map[string]string{"email": email, "password": password}, &res, 200)
	if err != nil {
		return "", err
	}
	if res.Token == "" {
		return "", fmt.Errorf("jeton absent")
	}
	return res.Token, nil
}

func (c *apiClient) register(ctx context.Context, email, password, role string) (account, error) {
	var user models.User
	if err := c.expect(ctx, http.MethodPost, "/auth/register", "", map[string]string{"email": email, "password": password, "role": role}, &user, 201); err != nil {
		return account{}, err
	}
	if user.ID < 1 || string(user.Role) != role {
		return account{}, fmt.Errorf("utilisateur créé invalide")
	}
	token, err := c.login(ctx, email, password)
	return account{ID: user.ID, Token: token}, err
}

func dropPath(id int64) string  { return fmt.Sprintf("/drops/%d", id) }
func orderPath(id int64) string { return fmt.Sprintf("/orders/%d", id) }

func (c *apiClient) createDrop(ctx context.Context, token, name string, stock int) (models.Drop, error) {
	var d models.Drop
	now := time.Now().UTC()
	err := c.expect(ctx, http.MethodPost, "/drops", token, map[string]any{"product": name, "description": "Simulation de concurrence DropZone", "price_cents": 1000, "initial_stock": stock, "opens_at": now.Add(-time.Minute), "closes_at": now.Add(time.Hour)}, &d, 201)
	if err == nil && (d.ID < 1 || d.InitialStock != int64(stock)) {
		err = fmt.Errorf("drop créé invalide")
	}
	return d, err
}

func (c *apiClient) stats(ctx context.Context, token string, id int64) (models.DropStats, error) {
	var s models.DropStats
	err := c.expect(ctx, http.MethodGet, dropPath(id)+"/stats", token, nil, &s, 200)
	return s, err
}
