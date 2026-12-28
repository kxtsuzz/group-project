package main

import (
	"context"
	"net/http"
)

type uiLanguageKey struct{}

func withUILanguage(r *http.Request, lang string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), uiLanguageKey{}, lang))
}

func uiError(w http.ResponseWriter, r *http.Request, msg string, code int) {
	lang, _ := r.Context().Value(uiLanguageKey{}).(string)
	if lang != "en" && lang != "ru" {
		lang = readCookie(r, "language")
		if jsonTaskSave(r) {
			if h := r.Header.Get("X-TaskCloud-UI-Language"); h == "ru" || h == "en" {
				lang = h
			}
		}
	}
	ui := profileUI{Language: lang}
	if jsonTaskSave(r) {
		sendTaskJSON(w, code, map[string]string{"error": ui.T(msg)})
		return
	}
	http.Error(w, ui.T(msg), code)
}

func (ui profileUI) Column(id int, name string) string {
	defaults := [...]string{"К выполнению", "В работе", "Готово"}
	if id >= 0 && id < len(defaults) && defaults[id] == name {
		return ui.T(name)
	}
	return name
}

var english = map[string]string{
	"Данные отправлены. Ожидаем сохранения…": "Data sent. Waiting for the board to save…",
	"Передача данных":                        "Data transfer",
	"Отправка данных…":                       "Sending data…",
	"Не удалось подтвердить сохранение. Перед повтором проверь доску в новой вкладке. Черновик остался в этой форме.": "Save not confirmed. Check the board in a new tab before retrying. Your draft is still in this form.",
	"Общий проект":      "Shared project",
	"Свой проект":       "Your project",
	"Каталог проектов":  "Project catalog",
	"Доски проекта":     "Project boards",
	"Позиция в колонке": "Position in column",
	"Автор":             "Author",
	"Карточка":          "Card",
	"Создана":           "Created",
	"Имя недоступно":    "Name unavailable",
	"Обновлена":         "Updated",
	"Не указано":        "Not specified",
	"Проект с таким названием уже есть":                   "A project with this name already exists",
	"Переименовать проект":                                "Rename project",
	"Прежняя колонка недоступна":                          "Previous column unavailable",
	"Сначала перенеси активные карточки в другую колонку": "Move active cards to another column first",
	"Не удалось сохранить архив колонок":                  "Could not save the column archive",
	"В архиве пока нет колонок":                           "No archived columns yet",
	"Завершающую колонку нельзя архивировать":             "The completion column cannot be archived",
	"Перенести колонку в архив?":                          "Archive this column?",
	"Архив колонок":                                       "Archived columns",
	"Карточки и данные не стираются.":                     "Cards and data will be kept.",
	"Имя занято архивной колонкой":                        "An archived column already has this name",
	"Единственную колонку нельзя архивировать":            "The only column cannot be archived",
	"Порядок колонок изменился. Обнови доску":             "Column order has changed. Refresh the board.",
	"Порядок колонок":                                     "Column order",
	"Ниже":                                                "Move down",
	"Выше":                                                "Move up",
	"Завершающая колонка, всегда последняя":               "Completion column, always last",
	"Для перестановки нужны две незавершающие колонки.":   "To reorder columns, add at least two columns before the completion column.",
	"Выберите колонку для восстановления":                 "Select a column for the restored card",
	"Перенести карточку в архив?":                         "Archive this card?",
	"Архив карточек":                                      "Archived cards",
	"Восстановить":                                        "Restore",
	"Карточка и её вложения сохранятся. Несохранённые изменения не попадут в архив.": "The card and its attachments will be kept. Unsaved edits will not be archived.",
	"Прежняя колонка":                  "Previous column",
	"Колонка удалена":                  "Column removed",
	"Выберите колонку":                 "Choose a column",
	"Дата архивации":                   "Archived at",
	"В архив":                          "Archive",
	"В архиве пока нет карточек":       "No archived cards yet",
	"Доска с таким названием уже есть": "A board with this name already exists",
	"Название доски":                   "Board name",
	"Доска проекта":                    "Project board",
	"Новая доска":                      "New board",
	"Основная доска":                   "Main board",
	"Проект":                           "Project",
	"Продолжить":                       "Continue",
	"Выберите проект":                  "Choose a project",
	"Назад":                            "Back",
	"Подтвердите выбранный проект":     "Confirm the selected project",
	"Не удалось архивировать проект":   "Could not archive the project",
	"Удалить проект":                   "Delete project",
	"Все участники, включая владельца, потеряют доступ. Данные останутся на диске.": "Everyone, including the owner, will lose access. The data will remain on disk.",
	"Введи точное название проекта":                            "Enter the exact project name",
	"Нет доступных проектов":                                   "No accessible projects",
	"Описание проекта":                                         "Project description",
	"Изменить описание":                                        "Edit description",
	"Добавить описание":                                        "Add description",
	"Необязательно, до 1000 символов":                          "Optional, up to 1000 characters",
	"Описание проекта должно содержать не более 1000 символов": "Project description must be 1000 characters or fewer",
	"Не удалось сохранить описание проекта":                    "Could not save the project description",
	"Вложения":                    "Attachments",
	"Добавить файлы":              "Add files",
	"До 25 МБ за одно сохранение": "Up to 25 MB per save",
	"Не удалось прочитать форму. Лимит загрузки — 25 МБ": "Could not read the form. Upload limit is 25 MB",
	"Недопустимое имя файла":                             "Invalid file name",
	"Не удалось сохранить вложение":                      "Could not save attachment",
	"Скачать": "Download",
	"Общий размер файлов превышает 25 МБ": "Combined file size exceeds 25 MB",
	"Исполнители": "Assignees",
	"Проверь исполнителей и обнови доску":         "Check the assignees and refresh the board",
	"Введи название от 1 до 70 символов":          "Enter a name between 1 and 70 characters",
	"Не удалось сохранить проект":                 "Could not save project",
	"Введи название от 1 до 50 символов":          "Enter a name between 1 and 50 characters",
	"Колонка не найдена":                          "Column not found",
	"На доске уже есть колонка с таким названием": "A column with this name already exists",
	"Укажи колонку":                               "Choose a column",
	"Сначала перенеси задачи в другую колонку":    "Move the tasks to another column first",
	"Оставь хотя бы одну колонку":                 "Keep at least one column",
	"Не удалось сохранить колонки":                "Could not save columns",
	"Ошибка формы":                                "Invalid form",
	"Выбери колонку":                              "Choose a column",
	"Задача не найдена":                           "Task not found",
	"Проверь название и описание":                 "Check the title and description",
	"Проверь дату выполнения":                     "Check the due date",
	"Проверь выбранные метки":                     "Check the selected labels",
	"Не удалось сохранить доску":                  "Could not save board",
	"Нет доступа к проекту":                       "Project access denied",
	"Недостаточно прав для изменения проекта":     "You cannot modify this project",
	"Провайдер не настроен":                       "Provider not configured",
	"Недостаточно прав":                           "Permission denied",
	"Неизвестное действие":                        "Unknown action",
	"Ссылка использована, отменена или устарела. Попроси новое приглашение.": "This invitation is no longer valid. Request a new link.",
	"Проекты":               "Projects",
	"Текущий проект":        "Current project",
	"Новый проект":          "New project",
	"Команда":               "Team",
	"Доска задач":           "Task board",
	"Всего задач":           "Total tasks",
	"Завершено":             "Completed",
	"Колонка":               "Column",
	"Новая задача":          "New task",
	"Переименовать колонку": "Rename column",
	"Переименовать":         "Rename",
	"Изменить задачу":       "Edit task",
	"Изменить":              "Edit",
	"Срок":                  "Due",
	"Колонка задачи":        "Column for",
	"Здесь будут завершённые задачи": "Completed tasks will appear here",
	"Пока нет задач":                 "No tasks yet",
	"Добавить задачу":                "Add task",
	"Название":                       "Title",
	"Например, собрать команду":      "For example, build a team",
	"Описание":                       "Description",
	"Срок выполнения":                "Due date",
	"Метки":                          "Labels",
	"Отмена":                         "Cancel",
	"Создать":                        "Create",
	"Удалить задачу без возможности восстановления": "Permanently delete this task",
	"Удалить":          "Delete",
	"Название проекта": "Project name",
	"Например, Учёба":  "For example, Study",
	"Если такое название уже есть, откроется существующий проект": "If the name already exists, that project will open",
	"Новая колонка":         "New column",
	"Название колонки":      "Column name",
	"Например, На проверке": "For example, In review",
	"Сохранить":             "Save",
	"Удалить пустую колонку? Последняя колонка будет считаться завершённой": "Delete this empty column? Tasks in the last column will count as completed",
	"Задачи здесь по-прежнему будут считаться завершёнными":                 "Tasks here will still count as completed",
	"Для удаления добавь другую колонку":                                    "Add another column first",
	"Для удаления перенеси все задачи в другую колонку":                     "Move all tasks to another column first",
	"Такая колонка уже есть на доске":                                       "A column with this name already exists",
	"Задача":              "Task",
	"Просрочено":          "Overdue",
	"Сегодня":             "Today",
	"К доске":             "Back to board",
	"Команда проекта":     "Project team",
	"Ваша роль":           "Your role",
	"Пригласить в проект": "Invite to project",
	"Роль приглашённого":  "Invitation role",
	"Участник":            "Member",
	"Наблюдатель":         "Viewer",
	"Владелец":            "Owner",
	"Администратор":       "Administrator",
	"Создать ссылку":      "Create link",
	"Одно приглашение действует 24 часа для одного аккаунта. В локальной версии открой ссылку на этом компьютере в другом браузере или приватном окне": "Each link works once for 24 hours. Open it on this computer in another browser or a private window",
	"Скопируй ссылку до ухода со страницы": "Copy the link before leaving this page",
	"Скопировать": "Copy link",
	"Скопировано": "Copied",
	"Нажми":       "Press",
	"Роль":        "Role",
	"Закрыть доступ этому пользователю": "Revoke access for this user",
	"Исключить":            "Remove",
	"Активные приглашения": "Active invitations",
	"до":          "until",
	"Отозвать":    "Revoke",
	"Приглашение": "Invitation",
	"приглашает тебя в проект": "invited you to join",
	"Аккаунт":             "Account",
	"Принять приглашение": "Accept invitation",
	"Вход":                "Sign in",
	"Вход в":              "Sign in to",
	"У каждого аккаунта свои проекты. Старые доски доступны в локальном режиме": "Each account has its own projects. Your previous boards are available in local mode",
	"Вход не завершён. Начни заново и подтверди доступ к профилю":               "Sign-in failed. Try again and grant profile access",
	"Войти через":                          "Sign in with",
	"пока не подключён":                    "is not connected yet",
	"Войти через Яндекс":                   "Sign in with Yandex",
	"Яндекс":                               "Yandex",
	"Вернуться к доске":                    "Back to board",
	"Меню профиля":                         "Profile menu",
	"Настройки":                            "Settings",
	"Выйти":                                "Sign out",
	"Выйти на всех устройствах":            "Sign out on all devices",
	"Войти по коду устройства":             "Sign in with a device code",
	"Ввести код устройства":                "Enter a device code",
	"Завершить все сеансы этого аккаунта?": "End all sessions for this account?",
	"Настройки профиля":                    "Profile settings",
	"Закрыть":                              "Close",
	"Выбрать фото":                         "Choose photo",
	"или":                                  "or",
	"до 5 МБ":                              "up to 5 MB",
	"Язык интерфейса":                      "Interface language",
	"Размер файла превышает 5 МБ":          "The file exceeds 5 MB",
	"Выбери изображение JPG или JPEG":      "Choose a JPG or JPEG image",
	"Выбери фото до 32 мегапикселей":       "Choose a photo up to 32 megapixels",
	"Войди в аккаунт заново":               "Please sign in again",
	"Не удалось сохранить настройки":       "Could not save your settings",
	"Войти":                                "Sign in",
	"Срочно":                               "Urgent",
	"Ошибка":                               "Bug",
	"Идея":                                 "Idea",
	"Дизайн":                               "Design",
	"Разработка":                           "Development",
	"Проверка":                             "Review",
	"К выполнению":                         "To do",
	"В работе":                             "In progress",
	"Готово":                               "Done",
	"Мой проект":                           "My project",
	"общий":                                "shared",
}

func (ui profileUI) T(key string) string {
	if ui.Language == "en" {
		if value, ok := english[key]; ok {
			return value
		}
	}
	return key
}
