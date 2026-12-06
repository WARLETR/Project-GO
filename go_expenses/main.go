package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var repo ExpenseRepository

type contextKey string

const userKey contextKey = "userID"

// Обёртка над ResponseWriter чтобы запомнить HTTP-статус для логов
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// Мидлварь для логирования всех запросов (метод, путь, код ответа, время)
func LoggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		log.Printf("%s %s -> %d (%v)", r.Method, r.URL.Path, sw.status, time.Since(start))
	})
}

// Мидлварь для перехвата паники через recover(), чтобы сервер не падал
func RecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if err := recover(); err != nil {
				log.Printf("ПАНИКА: %v", err)
				renderError(w, 500, "Внутренняя ошибка сервера")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Собираем страницу целиком и после этого отправляем ответ
func renderPage(w http.ResponseWriter, code int, file string, data any) {
	tmpl, err := template.ParseFiles("templates/layout.html", "templates/"+file)
	var page bytes.Buffer
	if err == nil {
		err = tmpl.ExecuteTemplate(&page, "layout", data)
	}
	if err != nil {
		log.Println(err)
		http.Error(w, "Ошибка шаблона", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	w.Write(page.Bytes())
}

// Функция для вывода красивых страниц ошибок 404 и 500
func renderError(w http.ResponseWriter, code int, msg string) {
	file := "500.html"
	if code == http.StatusNotFound {
		file = "404.html"
	}
	renderPage(w, code, file, struct{ Error string }{msg})
}

func serverError(w http.ResponseWriter, err error) {
	log.Println(err)
	renderError(w, 500, "Внутренняя ошибка сервера")
}

// Мидлварь для проверки авторизации
func AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("session_token")
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		userId, ok := sessionUser(cookie.Value)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		ctx := context.WithValue(r.Context(), userKey, userId)
		next(w, r.WithContext(ctx))
	}
}

// Страница регистрации
func RegisterPage(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		renderPage(w, 200, "register.html", nil)
		return
	}

	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	if email == "" || len(password) < 4 || len(password) > 72 {
		renderPage(w, 400, "register.html", struct{ Error string }{
			"Введите email и пароль длиной от 4 до 72 байт",
		})
		return
	}

	// Хешируем пароль
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		serverError(w, err)
		return
	}

	err = repo.CreateUser(email, string(hashedPassword))
	if errors.Is(err, sql.ErrNoRows) {
		renderPage(w, 400, "register.html", struct{ Error string }{
			"Пользователь с таким email уже существует",
		})
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// Страница входа
func LoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		renderPage(w, 200, "login.html", nil)
		return
	}

	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	user, err := repo.GetUserByEmail(email)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		serverError(w, err)
		return
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		renderPage(w, 401, "login.html", struct{ Error string }{"Неверный логин или пароль"})
		return
	}

	// Генерируем токен и сохраняем сессию
	token, expires := newSession(user.Id)
	http.SetCookie(w, &http.Cookie{
		Name: "session_token", Value: token, Path: "/",
		Expires: expires, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Страница выхода
func LogoutPage(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("session_token"); err == nil {
		removeSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: "session_token", Path: "/", MaxAge: -1, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// Одна проверка для добавления и редактирования
func expenseFromForm(r *http.Request, userId int) (Expense, string) {
	amount, amountErr := strconv.Atoi(r.FormValue("amount"))
	categoryId, catErr := strconv.Atoi(r.FormValue("category_id"))
	e := Expense{
		UserId: userId, Amount: amount, CategoryId: categoryId,
		Description: strings.TrimSpace(r.FormValue("description")),
		Date:        r.FormValue("date"),
	}

	if amountErr != nil || amount <= 0 {
		return e, "Сумма должна быть положительным целым числом"
	}
	if catErr != nil || categoryId <= 0 {
		return e, "Выберите категорию траты"
	}
	if e.Description == "" {
		return e, "Введите описание расхода"
	}
	if _, err := time.Parse("2006-01-02", e.Date); err != nil {
		return e, "Укажите корректную дату"
	}
	return e, ""
}

// Главная страница: обработка формы POST и вывод списка с фильтрами GET
func MainPage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	var formErr string
	var exp Expense

	// Обработка отправки формы добавления траты
	if r.Method == http.MethodPost {
		exp, formErr = expenseFromForm(r, userId)
		if formErr == "" {
			err := repo.Create(exp)
			if errors.Is(err, errCategory) {
				formErr = "Выберите существующую категорию"
			} else if err != nil {
				serverError(w, err)
				return
			} else {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
		}
	}

	// Считываем параметры фильтрации из адресной строки
	query := r.URL.Query()
	category := query.Get("category")
	dateFrom := query.Get("date_from")
	dateTo := query.Get("date_to")

	expenses, err := repo.GetAllFiltered(userId, category, dateFrom, dateTo)
	if err != nil {
		serverError(w, err)
		return
	}
	categories, err := repo.GetCategories()
	if err != nil {
		serverError(w, err)
		return
	}

	data := struct {
		Expenses    []Expense
		Categories  []Category
		SelectedCat string
		DateFrom    string
		DateTo      string
		Error       string
		OldAmount   string
		OldDesc     string
		OldDate     string
		OldCat      int
	}{
		Expenses: expenses, Categories: categories, SelectedCat: category,
		DateFrom: dateFrom, DateTo: dateTo, Error: formErr,
		OldAmount: r.PostFormValue("amount"), OldDesc: exp.Description,
		OldDate: exp.Date, OldCat: exp.CategoryId,
	}

	code := http.StatusOK
	if formErr != "" {
		code = http.StatusBadRequest
	}
	renderPage(w, code, "index.html", data)
}

// Страница удаления записи по id
func DeletePage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil || id <= 0 {
		renderError(w, 404, "Трата не найдена")
		return
	}

	err = repo.Delete(id, userId)
	if errors.Is(err, sql.ErrNoRows) {
		renderError(w, 404, "Трата не найдена")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Страница редактирования траты (GET - показать форму со старыми данными, POST - сохранить)
func EditPage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	idText := r.URL.Query().Get("id")
	if r.Method == http.MethodPost {
		idText = r.PostFormValue("id")
	}
	id, err := strconv.Atoi(idText)
	if err != nil || id <= 0 {
		renderError(w, 404, "Трата не найдена")
		return
	}

	exp, err := repo.GetByID(id, userId)
	if errors.Is(err, sql.ErrNoRows) {
		renderError(w, 404, "Трата не найдена")
		return
	}
	if err != nil {
		serverError(w, err)
		return
	}

	var formErr string
	if r.Method == http.MethodPost {
		exp, formErr = expenseFromForm(r, userId)
		exp.Id = id
		if formErr == "" {
			err := repo.Update(exp)
			if errors.Is(err, errCategory) {
				formErr = "Выберите существующую категорию"
			} else if errors.Is(err, sql.ErrNoRows) {
				renderError(w, 404, "Трата не найдена")
				return
			} else if err != nil {
				serverError(w, err)
				return
			} else {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
		}
	}

	categories, err := repo.GetCategories()
	if err != nil {
		serverError(w, err)
		return
	}
	data := struct {
		Exp        Expense
		Categories []Category
		Error      string
	}{exp, categories, formErr}

	code := http.StatusOK
	if formErr != "" {
		code = http.StatusBadRequest
	}
	renderPage(w, code, "edit.html", data)
}

// Страница со статистикой
func StatsPage(w http.ResponseWriter, r *http.Request) {
	renderPage(w, 200, "stats.html", nil)
}

// API для кругового графика по категориям
func StatsByCategoryAPI(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	query := r.URL.Query()
	stats, err := repo.GetStatsByCategory(userId, query.Get("date_from"), query.Get("date_to"))
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// API для столбчатого графика по месяцам
func StatsByMonthAPI(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	stats, err := repo.GetStatsByMonth(userId, r.URL.Query().Get("year"))
	if err != nil {
		serverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// Страница "О проекте"
func AboutPage(w http.ResponseWriter, r *http.Request) {
	renderPage(w, 200, "about.html", nil)
}

// Страница Ping-Pong проверки
func PingPage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Write([]byte("pong"))
}

// Тестовый маршрут для проверки перехвата паники
func PanicTestPage(w http.ResponseWriter, r *http.Request) {
	panic("тестовая паника для проверки recover")
}

func main() {
	cfg, err := LoadConfig()
	if err != nil {
		log.Fatal(err)
	}
	sessionKey = []byte(cfg.SessionSecret)

	// Подключение к базе данных SQLite
	db, err := sql.Open("sqlite", cfg.DBPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// Для учебного сервера достаточно одного соединения с SQLite
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		log.Fatal(err)
	}
	repo = ExpenseRepository{db: db}
	if err := repo.Init(); err != nil {
		log.Fatal(err)
	}

	// Создание и настройка маршрутизатора
	mux := http.NewServeMux()
	mux.HandleFunc("GET /register", RegisterPage)
	mux.HandleFunc("POST /register", RegisterPage)
	mux.HandleFunc("GET /login", LoginPage)
	mux.HandleFunc("POST /login", LoginPage)
	mux.HandleFunc("GET /logout", LogoutPage)
	mux.HandleFunc("GET /{$}", AuthMiddleware(MainPage))
	mux.HandleFunc("POST /{$}", AuthMiddleware(MainPage))
	mux.HandleFunc("POST /delete", AuthMiddleware(DeletePage))
	mux.HandleFunc("GET /edit", AuthMiddleware(EditPage))
	mux.HandleFunc("POST /edit", AuthMiddleware(EditPage))
	mux.HandleFunc("GET /stats", AuthMiddleware(StatsPage))
	mux.HandleFunc("GET /export", AuthMiddleware(ExportPage))
	mux.HandleFunc("GET /api/stats/by-category", AuthMiddleware(StatsByCategoryAPI))
	mux.HandleFunc("GET /api/stats/by-month", AuthMiddleware(StatsByMonthAPI))
	mux.HandleFunc("GET /about", AboutPage)
	mux.HandleFunc("/ping", PingPage)
	mux.HandleFunc("GET /panic", PanicTestPage)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))

	// Для неизвестных адресов показываем свою страницу 404
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pattern := mux.Handler(r)
		if pattern == "" {
			// ServeMux сам различает неизвестный путь и неподходящий метод
			methods := []string{http.MethodGet, http.MethodPost}
			for _, method := range methods {
				probe := r.Clone(r.Context())
				probe.Method = method
				if _, match := mux.Handler(probe); match != "" {
					mux.ServeHTTP(w, r)
					return
				}
			}
			renderError(w, 404, "Страница не найдена")
			return
		}
		mux.ServeHTTP(w, r)
	})

	// Оборачиваем роутер в логирование и перехват паники
	log.Println("Сервер запущен на http://localhost:" + cfg.Port)
	if err := http.ListenAndServe(":"+cfg.Port, LoggingMiddleware(RecoverMiddleware(handler))); err != nil {
		log.Fatal(err)
	}
}
