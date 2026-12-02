package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var repo ExpenseRepository

// Хранилище сессий в оперативной памяти: токен -> user_id
var sessions = make(map[string]int)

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
		next.ServeHTTP(swOrW(w), r)
	})
}

func swOrW(w http.ResponseWriter) http.ResponseWriter {
	return w
}

// Функция для вывода красивых страниц ошибок 404 и 500
func renderError(w http.ResponseWriter, code int, msg string) {
	w.WriteHeader(code)
	file := "templates/500.html"
	if code == 404 {
		file = "templates/404.html"
	}
	tmpl, err := template.ParseFiles("templates/layout.html", file)
	if err != nil {
		http.Error(w, msg, code)
		return
	}
	tmpl.ExecuteTemplate(w, "layout", struct{ Error string }{Error: msg})
}

// Мидлварь для проверки авторизации
func AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/delete" && r.URL.Path != "/edit" && r.URL.Path != "/stats" && r.URL.Path != "/api/stats/by-category" && r.URL.Path != "/api/stats/by-month" {
			renderError(w, 404, "Страница не найдена")
			return
		}

		cookie, err := r.Cookie("session_token")
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		userId, ok := sessions[cookie.Value]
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
		tmpl, err := template.ParseFiles("templates/layout.html", "templates/register.html")
		if err != nil {
			renderError(w, 500, "Ошибка шаблона")
			return
		}
		tmpl.ExecuteTemplate(w, "layout", nil)
		return
	}

	if r.Method == http.MethodPost {
		r.ParseForm()
		email := r.FormValue("email")
		password := r.FormValue("password")

		if email == "" || len(password) < 4 {
			tmpl, _ := template.ParseFiles("templates/layout.html", "templates/register.html")
			tmpl.ExecuteTemplate(w, "layout", struct{ Error string }{Error: "Введите email и пароль (не короче 4 символов)"})
			return
		}

		// Хешируем пароль
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			renderError(w, 500, "Ошибка хеширования")
			return
		}

		err = repo.CreateUser(email, string(hashedPassword))
		if err != nil {
			tmpl, _ := template.ParseFiles("templates/layout.html", "templates/register.html")
			tmpl.ExecuteTemplate(w, "layout", struct{ Error string }{Error: "Пользователь с таким email уже существует"})
			return
		}

		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}
}

// Страница входа
func LoginPage(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		tmpl, err := template.ParseFiles("templates/layout.html", "templates/login.html")
		if err != nil {
			renderError(w, 500, "Ошибка шаблона")
			return
		}
		tmpl.ExecuteTemplate(w, "layout", nil)
		return
	}

	if r.Method == http.MethodPost {
		r.ParseForm()
		email := r.FormValue("email")
		password := r.FormValue("password")

		user, err := repo.GetUserByEmail(email)
		if err != nil {
			tmpl, _ := template.ParseFiles("templates/layout.html", "templates/login.html")
			tmpl.ExecuteTemplate(w, "layout", struct{ Error string }{Error: "Неверный логин или пароль"})
			return
		}

		err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password))
		if err != nil {
			tmpl, _ := template.ParseFiles("templates/layout.html", "templates/login.html")
			tmpl.ExecuteTemplate(w, "layout", struct{ Error string }{Error: "Неверный логин или пароль"})
			return
		}

		// Генерируем токен и сохраняем сессию
		token := uuid.New().String()
		sessions[token] = user.Id

		http.SetCookie(w, &http.Cookie{
			Name:     "session_token",
			Value:    token,
			Expires:  time.Now().Add(24 * time.Hour),
			HttpOnly: true,
		})

		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// Страница выхода
func LogoutPage(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie("session_token")
	if err == nil {
		delete(sessions, cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session_token",
		Value:    "",
		Expires:  time.Now().Add(-1 * time.Hour),
		HttpOnly: true,
	})

	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// Главная страница: обработка формы POST и вывод списка с фильтрами GET
func MainPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		renderError(w, 404, "Страница не найдена")
		return
	}

	userId := r.Context().Value(userKey).(int)

	var formErr string
	var oldAmount, oldDesc, oldDate string
	var oldCat int

	// Обработка отправки формы добавления траты
	if r.Method == http.MethodPost {
		r.ParseForm()
		oldAmount = r.FormValue("amount")
		oldDesc = r.FormValue("description")
		oldDate = r.FormValue("date")
		oldCat, _ = strconv.Atoi(r.FormValue("category_id"))

		amount, err := strconv.Atoi(oldAmount)

		// Валидация полей на сервере
		if err != nil || amount <= 0 {
			formErr = "Сумма должна быть положительным числом"
		} else if oldCat == 0 {
			formErr = "Выберите категорию траты"
		} else if oldDesc == "" {
			formErr = "Описание не может быть пустым"
		} else if _, err := time.Parse("2006-01-02", oldDate); err != nil {
			formErr = "Укажите корректную дату"
		}

		if formErr == "" {
			newExpense := Expense{
				UserId:      userId,
				Amount:      amount,
				Description: oldDesc,
				Date:        oldDate,
				CategoryId:  oldCat,
			}

			repo.Create(newExpense)
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}

	// Считываем параметры фильтрации из адресной строки
	catFilter := r.URL.Query().Get("category")
	fromFilter := r.URL.Query().Get("date_from")
	toFilter := r.URL.Query().Get("date_to")

	expensesList := repo.GetAllFiltered(userId, catFilter, fromFilter, toFilter)
	categoriesList := repo.GetCategories()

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
		Expenses:    expensesList,
		Categories:  categoriesList,
		SelectedCat: catFilter,
		DateFrom:    fromFilter,
		DateTo:      toFilter,
		Error:       formErr,
		OldAmount:   oldAmount,
		OldDesc:     oldDesc,
		OldDate:     oldDate,
		OldCat:      oldCat,
	}

	// Генерация интерфейса главной страницы через шаблонизатор
	tmpl, err := template.ParseFiles("templates/layout.html", "templates/index.html")
	if err != nil {
		renderError(w, 500, "Ошибка шаблона")
		return
	}

	tmpl.ExecuteTemplate(w, "layout", data)
}

// Страница удаления записи по id
func DeletePage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	id_str := r.URL.Query().Get("id")
	id, _ := strconv.Atoi(id_str)
	repo.Delete(id, userId)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Страница редактирования траты (GET - показать форму со старыми данными, POST - сохранить)
func EditPage(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)

	if r.Method == "POST" {
		r.ParseForm()
		id, _ := strconv.Atoi(r.FormValue("id"))
		amount, err := strconv.Atoi(r.FormValue("amount"))
		description := r.FormValue("description")
		date := r.FormValue("date")
		catID, _ := strconv.Atoi(r.FormValue("category_id"))

		exp := Expense{
			Id:          id,
			UserId:      userId,
			Amount:      amount,
			Description: description,
			Date:        date,
			CategoryId:  catID,
		}

		// Проверка при редактировании
		var formErr string
		if err != nil || amount <= 0 {
			formErr = "Сумма должна быть больше нуля"
		} else if description == "" {
			formErr = "Введите описание расхода"
		} else if _, err := time.Parse("2006-01-02", date); err != nil {
			formErr = "Неверный формат даты"
		}

		if formErr != "" {
			categoriesList := repo.GetCategories()
			data := struct {
				Exp        Expense
				Categories []Category
				Error      string
			}{
				Exp:        exp,
				Categories: categoriesList,
				Error:      formErr,
			}
			tmpl, _ := template.ParseFiles("templates/layout.html", "templates/edit.html")
			tmpl.ExecuteTemplate(w, "layout", data)
			return
		}

		repo.Update(exp)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	id_str := r.URL.Query().Get("id")
	id, _ := strconv.Atoi(id_str)
	exp := repo.GetByID(id, userId)
	if exp.Id == 0 {
		renderError(w, 404, "Трата не найдена")
		return
	}
	categoriesList := repo.GetCategories()

	data := struct {
		Exp        Expense
		Categories []Category
		Error      string
	}{
		Exp:        exp,
		Categories: categoriesList,
	}

	tmpl, err := template.ParseFiles("templates/layout.html", "templates/edit.html")
	if err != nil {
		renderError(w, 500, "Ошибка шаблона")
		return
	}

	tmpl.ExecuteTemplate(w, "layout", data)
}

// Страница со статистикой (6 этап)
func StatsPage(w http.ResponseWriter, r *http.Request) {
	tmpl, err := template.ParseFiles("templates/layout.html", "templates/stats.html")
	if err != nil {
		renderError(w, 500, "Ошибка шаблона")
		return
	}
	tmpl.ExecuteTemplate(w, "layout", nil)
}

// API для кругового графика по категориям (6 этап)
func StatsByCategoryAPI(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	dateFrom := r.URL.Query().Get("date_from")
	dateTo := r.URL.Query().Get("date_to")

	stats := repo.GetStatsByCategory(userId, dateFrom, dateTo)
	if stats == nil {
		stats = []CatStat{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// API для столбчатого графика по месяцам (6 этап)
func StatsByMonthAPI(w http.ResponseWriter, r *http.Request) {
	userId := r.Context().Value(userKey).(int)
	year := r.URL.Query().Get("year")

	stats := repo.GetStatsByMonth(userId, year)
	if stats == nil {
		stats = []MonthStat{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// Страница "О проекте"
func AboutPage(w http.ResponseWriter, r *http.Request) {
	tmpl, err := template.ParseFiles("templates/layout.html", "templates/about.html")
	if err != nil {
		renderError(w, 500, "Ошибка")
		return
	}
	tmpl.ExecuteTemplate(w, "layout", nil)
}

// Страница Ping-Pong проверки
func PingPage(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("pong"))
}

// Тестовый маршрут для проверки перехвата паники (7 этап)
func PanicTestPage(w http.ResponseWriter, r *http.Request) {
	panic("тестовая паника для проверки recover")
}

func main() {
	// Подключение к базе данных SQLite
	db, err := sql.Open("sqlite", "expenses.db")
	if err != nil {
		log.Fatal(err)
	}

	// Автоматическое создание таблиц, если их нет
	db.Exec("CREATE TABLE IF NOT EXISTS categories (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT)")
	db.Exec("CREATE TABLE IF NOT EXISTS users (id INTEGER PRIMARY KEY AUTOINCREMENT, email TEXT UNIQUE, password_hash TEXT)")
	db.Exec("CREATE TABLE IF NOT EXISTS expenses (id INTEGER PRIMARY KEY AUTOINCREMENT, amount INTEGER, description TEXT, date TEXT, category_id INTEGER, user_id INTEGER)")

	// Заполнение дефолтных категорий, если таблица пустая
	var count int
	db.QueryRow("SELECT COUNT(*) FROM categories").Scan(&count)
	if count == 0 {
		db.Exec("INSERT INTO categories (name) VALUES ('Еда')")
		db.Exec("INSERT INTO categories (name) VALUES ('Транспорт')")
		db.Exec("INSERT INTO categories (name) VALUES ('Развлечения')")
		db.Exec("INSERT INTO categories (name) VALUES ('ЖКХ')")
	}

	repo = ExpenseRepository{db: db}

	// Создание и настройка маршрутизатора
	mux := http.NewServeMux()
	mux.HandleFunc("/register", RegisterPage)
	mux.HandleFunc("/login", LoginPage)
	mux.HandleFunc("/logout", LogoutPage)
	mux.HandleFunc("/", AuthMiddleware(MainPage))
	mux.HandleFunc("/delete", AuthMiddleware(DeletePage))
	mux.HandleFunc("/edit", AuthMiddleware(EditPage))
	mux.HandleFunc("/stats", AuthMiddleware(StatsPage))
	mux.HandleFunc("/api/stats/by-category", AuthMiddleware(StatsByCategoryAPI))
	mux.HandleFunc("/api/stats/by-month", AuthMiddleware(StatsByMonthAPI))
	mux.HandleFunc("GET /about", AboutPage)
	mux.HandleFunc("GET /ping", PingPage)
	mux.HandleFunc("/panic", PanicTestPage)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))

	// Оборачиваем роутер в логирование и перехват паники
	handler := LoggingMiddleware(RecoverMiddleware(mux))

	log.Println("Сервер запущен на http://localhost:8080")
	http.ListenAndServe(":8080", handler)
}
