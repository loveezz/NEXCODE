package codereview

import (
	"context"
	_ "embed"
	"errors"
	"nexcode/internal/pystatic"
)

//go:embed analyze.py
var script string

const reviewThreshold = 50

type Finding struct {
	Label  string `json:"label"`
	Points int    `json:"points"`
	Lines  []int  `json:"lines,omitempty"`
}

type Report struct {
	Status          string    `json:"status"`
	Reason          string    `json:"reason,omitempty"`
	Score           int       `json:"score"`
	ReviewSuggested bool      `json:"review_suggested"`
	Findings        []Finding `json:"findings"`
}

var rules = []struct {
	key, label string
	points     int
}{
	{"structured_docstring", "Секции аргументов или результата в докстринге", 25},
	{"typed_functions", "Более 80% функций имеют полностью аннотированные сигнатуры", 20},
	{"main_guard", "Проверка __name__ == \"__main__\" в файле короче 50 строк", 15},
	{"explicit_encoding", "Вызов open с явной кодировкой UTF-8", 15},
	{"builtins", "Использование isinstance, enumerate, zip, any или all", 10},
	{"specific_except", "Перехват конкретных исключений", 10},
	{"clean_style", "Базовые проверки форматирования пройдены", 15},
	{"debug_code", "Явные отладочные вызовы print или закомментированный код", -25},
	{"style_violations", "Нарушения базовых правил форматирования", -20},
	{"short_names", "Короткие имена переменных вне циклов", -15},
	{"range_len", "Итерация через range(len(...))", -20},
	{"exception_docstring", "Секция исключений в докстринге", 0},
	{"comment_phrase", "Шаблонная фраза в комментарии", 0},
	{"trivial_comment", "Комментарий непосредственно над простой конструкцией", 0},
	{"some_typed_functions", "Часть функций имеет полностью аннотированные сигнатуры", 0},
	{"typing", "Типы из модуля typing", 0},
	{"modern_typing", "Встроенные обобщённые типы, объединение через | или объявление type", 0},
	{"comprehension", "Генератор в any, all или sum, вложенное выражение или условие в генераторе", 0},
	{"walrus", "Оператор присваивания в выражении :=", 0},
	{"stdlib_idiom", "Идиомы collections, itertools, enumerate, zip или .get с нулём по умолчанию", 0},
	{"with_open", "Открытие файла в блоке with", 0},
	{"pathlib", "Операции с путями через pathlib", 0},
	{"main_guard_long", "Проверка __name__ == \"__main__\" в файле от 50 строк", 0},
	{"guard_clause", "Защитная проверка аргумента с исключением или ранним возвратом", 0},
	{"sorted_imports", "Импорты упорядочены по группам и алфавиту", 0},
}

func Analyze(ctx context.Context, python, code string, basic bool) (Report, error) {
	var result struct {
		Hits map[string][]int `json:"hits"`
	}
	reason, err := pystatic.Run(ctx, python, script, code, &result)
	if err != nil {
		return Report{}, err
	}
	if reason != "" {
		return Report{Status: "insufficient_data", Reason: reason}, nil
	}
	if result.Hits == nil {
		return Report{}, errors.New("invalid Python review response")
	}
	report := Report{Status: "analyzed", Findings: []Finding{}}
	for _, rule := range rules {
		lines := result.Hits[rule.key]
		if len(lines) == 0 {
			continue
		}
		if lines[0] == 0 {
			lines = nil
		}
		report.Findings = append(report.Findings, Finding{Label: rule.label, Points: rule.points, Lines: lines})
		report.Score += rule.points
	}
	report.ReviewSuggested = basic && report.Score > reviewThreshold
	return report, nil
}
