package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/HopperAlex04/Chirpy/internal/auth"
	"github.com/HopperAlex04/Chirpy/internal/database"
	"github.com/google/uuid"

	"github.com/joho/godotenv"
	_ "github.com/lib/pq"
)

type apiConfig struct {
	fileserverHits atomic.Int32
	db             *database.Queries
	platform       string
}

type User struct {
	ID        uuid.UUID `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Email     string    `json:"email"`
}

type Chirp struct {
	ID        uuid.UUID     `json:"id"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
	Body      string        `json:"body"`
	User_id   uuid.NullUUID `json:"user_id"`
}

// Note- when doing middleware, the idea isn't "do the thing, return the handler" its
// "create a new handler which does the thing, and then serves the http of the next handler.
func (cfg *apiConfig) middlewareMetricsInc(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg.fileserverHits.Add(1)
		next.ServeHTTP(w, r)
	})
}

func main() {
	godotenv.Load()

	dbURL := os.Getenv("DB_URL")

	db, err := sql.Open("postgres", dbURL)

	if err != nil {
		return
	}

	mux := http.NewServeMux()
	server := http.Server{}
	server.Handler = mux
	server.Addr = ":7001"

	apiCfg := &apiConfig{}
	apiCfg.db = database.New(db)
	apiCfg.platform = os.Getenv("PLATFORM")

	mux.HandleFunc("GET /api/healthz", healthHandler)
	mux.HandleFunc("GET /admin/metrics", apiCfg.metricsHandler)
	mux.HandleFunc("POST /admin/reset", apiCfg.resetHandler)
	mux.HandleFunc("POST /api/validate_chirp", validateHandler)
	mux.HandleFunc("POST /api/users", apiCfg.newUserHandler)
	mux.HandleFunc("POST /api/chirps", apiCfg.chirpHandler)
	mux.HandleFunc("GET /api/chirps", apiCfg.chirpsHandler)
	mux.HandleFunc("GET /api/chirps/{chirpID}", apiCfg.singleChirpHandler)
	mux.HandleFunc("POST /api/login", apiCfg.loginHandler)

	handler := http.StripPrefix("/app", http.FileServer(http.Dir(".")))

	mux.Handle("/app/", apiCfg.middlewareMetricsInc(handler))

	server.ListenAndServe()
}

func healthHandler(w http.ResponseWriter, req *http.Request) {
	(*req).Header.Add("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

func (cfg *apiConfig) metricsHandler(w http.ResponseWriter, req *http.Request) {
	(*req).Header.Add("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(fmt.Sprintf("<html><body><h1>Welcome, Chirpy Admin</h1><p>Chirpy has been visited %d times!</p></body></html>", cfg.fileserverHits.Load())))
}

func (cfg *apiConfig) resetHandler(w http.ResponseWriter, req *http.Request) {
	(*req).Header.Add("Content-Type", "text/plain; charset=utf-8")
	cfg.fileserverHits.Store(0)
	if cfg.platform != "dev" {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	err := cfg.db.ResetUsers(req.Context())
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Database Error"}`))
		return
	}

}

func (cfg *apiConfig) chirpHandler(w http.ResponseWriter, req *http.Request) {
	type chirpContent struct {
		Body    string
		User_id uuid.NullUUID
	}

	decoder := json.NewDecoder(req.Body)
	chirpc := chirpContent{}

	err := decoder.Decode(&chirpc)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		out := []byte(`{"error": "Error Decoding Message"}`)
		w.Write(out)
		return
	}

	nsBody := sql.NullString{}
	nsBody.String = chirpc.Body
	nsBody.Valid = true
	params := database.CreateChirpParams{}
	params.Body = nsBody.String
	params.UserID = chirpc.User_id
	chirp, err := cfg.db.CreateChirp(req.Context(), params)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Database Error"}`))

		return
	}

	chirpOut := Chirp{}

	chirpOut.ID = chirp.ID
	chirpOut.CreatedAt = chirp.CreatedAt
	chirpOut.UpdatedAt = chirp.UpdatedAt
	chirpOut.Body = chirp.Body
	chirpOut.User_id = chirp.UserID

	if len(chirpOut.Body) > 140 {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Chirp too long"}`))
		return
	}
	chirpOut.Body = wordFilter(chirpOut.Body)
	mdata, err := json.Marshal(chirpOut)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Error Marshalling Message"}`))
		return
	}

	req.Header.Add("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)

	w.Write(mdata)
}

func validateHandler(w http.ResponseWriter, req *http.Request) {
	type message struct {
		Body string `json:"body"`
	}

	decoder := json.NewDecoder(req.Body)
	msg := message{}

	err := decoder.Decode(&msg)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		out := []byte(`{"error": "Error Decoding Message"}`)
		w.Write(out)
		return
	}
	if len(msg.Body) > 140 {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Chirp too long"}`))
		return
	}
	type cleanedmsg struct {
		Cleaned_body string `json:"cleaned_body"`
	}
	cmsg := cleanedmsg{}
	cmsg.Cleaned_body = wordFilter(msg.Body)
	data, err := json.Marshal(cmsg)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Error Marshalling Message"}`))
		return
	}

	req.Header.Add("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	w.Write(data)
}

func wordFilter(s string) string {

	words := strings.Split(s, " ")
	for i, word := range words {
		switch strings.ToLower(word) {
		case "kerfuffle", "sharbert", "fornax":
			words[i] = "****"
		}
	}
	return strings.Join(words, " ")
}

func (cfg *apiConfig) newUserHandler(w http.ResponseWriter, req *http.Request) {
	type userData struct {
		Password string `json:"password"`
		Email    string `json:"email"`
	}

	decoder := json.NewDecoder(req.Body)
	data := userData{}

	err := decoder.Decode(&data)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		out := []byte(`{"error": "Error Decoding New User Data"}`)
		w.Write(out)
		return
	}

	hashed_pw, err := auth.HashPassword(data.Password)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Hashing Error"}`))
		return
	}

	nsEmail := sql.NullString{}
	nsEmail.String = data.Email
	nsEmail.Valid = true

	params := database.CreateUserParams{
		Email:          nsEmail,
		HashedPassword: hashed_pw,
	}

	user, err := cfg.db.CreateUser(req.Context(), params)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Database Error"}`))
		return
	}

	cUser := User{}
	cUser.ID = user.ID
	cUser.CreatedAt = user.CreatedAt
	cUser.UpdatedAt = user.UpdatedAt
	cUser.Email = user.Email.String

	mdata, err := json.Marshal(cUser)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Error Marshalling Message"}`))
		return
	}

	req.Header.Add("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)

	w.Write(mdata)

}

func (cfg *apiConfig) chirpsHandler(w http.ResponseWriter, req *http.Request) {
	rawChirps, err := cfg.db.GetChirps(req.Context())

	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Database Error"}`))
		return
	}

	chirps := make([]Chirp, 0, 1)

	for _, chirp := range rawChirps {
		newChirp := Chirp{}
		newChirp.ID = chirp.ID
		newChirp.CreatedAt = chirp.CreatedAt
		newChirp.UpdatedAt = chirp.UpdatedAt
		newChirp.Body = chirp.Body
		newChirp.User_id = chirp.UserID

		chirps = append(chirps, newChirp)
	}

	mdata, err := json.Marshal(chirps)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Error Marshalling Message"}`))
		return
	}

	req.Header.Add("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	w.Write(mdata)
}

func (cfg *apiConfig) singleChirpHandler(w http.ResponseWriter, req *http.Request) {
	chirpID := req.PathValue("chirpID")

	parsedID, err := uuid.Parse(chirpID)

	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Invalid ID Format"}`))
		return
	}

	chirp, err := cfg.db.GetChirp(req.Context(), parsedID)

	if err != nil {
		// Check if the error is specifically "No Rows Found"
		if errors.Is(err, sql.ErrNoRows) { // Use pgx.ErrNoRows if using pgx driver
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"error": "Chirp not found"}`))
			return
		}

		// Some other database error happened (e.g., connection lost)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	chirpOut := Chirp{}

	chirpOut.ID = chirp.ID
	chirpOut.CreatedAt = chirp.CreatedAt
	chirpOut.UpdatedAt = chirp.UpdatedAt
	chirpOut.Body = chirp.Body
	chirpOut.User_id = chirp.UserID

	mdata, err := json.Marshal(chirpOut)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Error Marshalling Message"}`))
		return
	}

	req.Header.Add("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	w.Write(mdata)
}

func (cfg *apiConfig) loginHandler(w http.ResponseWriter, req *http.Request) {
	type userData struct {
		Password string `json:"password"`
		Email    string `json:"email"`
	}

	decoder := json.NewDecoder(req.Body)
	data := userData{}

	err := decoder.Decode(&data)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		out := []byte(`{"error": "Error Decoding New User Data"}`)
		w.Write(out)
		return
	}

	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Hashing Error"}`))
		return
	}

	nsEmail := sql.NullString{}
	nsEmail.String = data.Email
	nsEmail.Valid = true

	user, err := cfg.db.GetUserFromEmail(req.Context(), nsEmail)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error": "Database Error"}`))
		return
	}

	correct_pass, err := auth.CheckPasswordHash(data.Password, user.HashedPassword)

	if err != nil || !correct_pass {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error": "Incorrect email or password"}`))
		return
	}

	cUser := User{}
	cUser.ID = user.ID
	cUser.CreatedAt = user.CreatedAt
	cUser.UpdatedAt = user.UpdatedAt
	cUser.Email = user.Email.String

	mdata, err := json.Marshal(cUser)
	if err != nil {
		req.Header.Add("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": "Error Marshalling Message"}`))
		return
	}

	req.Header.Add("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	w.Write(mdata)
}
