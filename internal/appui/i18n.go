// Package appui — перевод интерфейса. Русский — язык исходника: на английский
// строки переводятся словарём, ключ в нём — русская фраза целиком. Составные
// фразы собираются из переведённых кусков, поэтому порядок слов у них общий
// для обоих языков.
//
// Язык задаётся настройкой («системный», «русский», «english») и читается при
// каждой сборке кадра: смена языка перестраивает окно, как смена темы.
package appui

import (
	"os"
	"strings"
)

// lang — текущий язык интерфейса: "ru" или "en". Меняется только из build()
// в потоке интерфейса, поэтому без замка.
var lang = "ru"

// tr переводит строку интерфейса на текущий язык. Незнакомые строки (имена
// треков и каналов, поля ввода Telegram) возвращаются как есть.
func tr(s string) string {
	if lang == "en" {
		if t, ok := en[s]; ok {
			return t
		}
	}
	return s
}

// uiLang — язык интерфейса по настройке: "" — как у системы.
func uiLang(setting string) string {
	switch setting {
	case "ru", "en":
		return setting
	}
	return systemLang()
}

// systemLang — язык системы по окружению; не определился — русский.
func systemLang() string {
	for _, v := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if s := os.Getenv(v); s != "" {
			l := strings.ToLower(s)
			if strings.HasPrefix(l, "ru") {
				return "ru"
			}
			if strings.HasPrefix(l, "en") {
				return "en"
			}
		}
	}
	return "ru"
}

// en — словарь английского. Формы множественного числа («трека», «треков»)
// переводятся тоже: русская логика их выбора даёт и верную английскую.
var en = map[string]string{
	// Вкладки и шапка.
	"Главная":   "Home",
	"Поиск":     "Search",
	"Медиатека": "Library",
	"Настройки": "Settings",
	"Тема: системная → светлая → тёмная": "Theme: system → light → dark",

	// Колонка.
	"ПОДБОРКИ":            "COLLECTIONS",
	"Любимое":             "Favorites",
	"Недавние":            "Recent",
	"ПЛЕЙЛИСТЫ":           "PLAYLISTS",
	"Пока нет плейлистов": "No playlists yet",
	"КАНАЛЫ":              "CHANNELS",
	"Каналы":              "Channels",
	"Войти":               "Sign in",
	"Аккаунт Telegram":    "Telegram account",
	"Сессия хранится только на этом компьютере": "The session stays on this computer only",
	"Выйти": "Sign out",

	// Панель плеера.
	"Ничего не играет":              "Nothing is playing",
	"В избранное":                   "Add to favorites",
	"Убрать из любимого":            "Remove from favorites",
	"Добавится в раздел «Любимое»":  "Will be added to «Favorites»",
	"Пропадёт из раздела «Любимое»": "Will disappear from «Favorites»",
	"Играть":                  "Play",
	"Пауза":                   "Pause",
	"Играть недавнее":         "Play recent",
	"Предыдущий трек":         "Previous track",
	"Следующий трек":          "Next track",
	"Очередь воспроизведения": "Playback queue",
	"Перемешать":              "Shuffle",
	"Повтор":                  "Repeat",

	// Меню трека.
	"Играть дальше":                                  "Play next",
	"Заменит очередь этим треком":                    "Replaces the queue with this track",
	"В конец очереди":                                "Add to queue end",
	"После всех треков в очереди":                    "After all the tracks in the queue",
	"В случайном порядке среди ещё не прозвучавших":  "In random order among the tracks not yet played",
	"Играть похожие":                                 "Play similar",
	"Радио: тот же исполнитель и канал":              "Radio: same artist and channel",
	"Переслать себе":                                 "Forward to myself",
	"Трек прилетит в «Избранное» Telegram":           "The track lands in Telegram's «Saved Messages»",
	"Трек прилетел в «Избранное»":                    "The track is in «Saved Messages»",
	"Не удалось переслать: ":                         "Couldn't forward: ",
	"Похожих не нашлось — библиотека ещё собирается": "No similar tracks yet — the library is still gathering",
	"Нужен вход в Telegram":                          "Sign in to Telegram first",
	"В плейлист…":                                    "Add to playlist…",
	"В один из ваших списков":                        "Into one of your lists",
	"Ещё": "More",

	// Диалог очереди.
	"Очередь пуста": "The queue is empty",
	" · строки %d–%d — при прокрутке подгрузятся соседние": " · rows %d–%d — scrolling loads the neighbors",

	// Диалоги плейлистов.
	"Добавить в плейлист": "Add to playlist",
	"Новый плейлист…":     "New playlist…",
	"Новый плейлист":      "New playlist",
	"Название":            "Name",
	"Создать":             "Create",

	// Диалог каналов.
	"Добавить каналы": "Add channels",
	"Музыка канала попадает в поиск и на главную.": "A channel's music goes into search and the home page.",
	"@username канала":   "Channel @username",
	"Добавить":           "Add",
	"Загружаем диалоги…": "Loading chats…",
	"уже добавлен":       "already added",
	"Закрыть":            "Close",
	"Ваши диалоги":       "Your chats",

	// Каталог музыкальных каналов (tlgrm.ru и tgreef.com).
	"Каталог музыкальных каналов": "Music channel catalog",
	"Каталог каналов":             "Channel catalog",
	"Загружаем…":                  "Loading…",
	" · догружаем":                " · still loading",
	"канал":                       "channel",
	"канала":                      "channels",
	"каналов":                     "channels",
	"подписчик":                   "subscriber",
	"подписчика":                  "subscribers",
	"подписчиков":                 "subscribers",
	"К списку ваших диалогов":     "Back to your chats",
	"Публичные каналы tlgrm.ru и tgreef.com — по числу подписчиков. Нажмите на строку, чтобы добавить канал в поиск.": "Public channels from tlgrm.ru and tgreef.com, by subscriber count. Click a row to add the channel to search.",
	"Название, @имя или жанр":    "Name, @username or genre",
	"Загружаем каталог каналов…": "Loading the channel catalog…",
	"Каталог каналов сейчас недоступен. Он соберётся при следующем запуске.": "The channel catalog is unavailable right now. It will load on the next launch.",
	"» в каталоге ничего нет":                                 "”",
	"Показаны %d из %d — остальные подгрузятся при прокрутке": "Showing %d of %d — the rest load as you scroll",
	"Каталог каналов недоступен: ":                            "The channel catalog is unavailable: ",
	"Каталог каналов загрузился не полностью — при следующем запуске попробуем снова": "The channel catalog loaded only partly — we'll try again on the next launch",

	// Главная.
	"Привет!":  "Hi!",
	"Привет, ": "Hi, ",
	"Без входа в Telegram доступна только демо-музыка": "Without signing in to Telegram only demo music is available",
	"Собираем музыку": "Collecting your music",
	"Граммофон приносит музыку из «Избранного» и публичных каналов — обычно это занимает около минуты. Подборки появятся сами.": "Gramofon brings music from your «Favorites» and public channels — it usually takes about a minute. The shelves appear on their own.",
	"Слушали недавно":          "Recently played",
	"Открыть":                  "Open",
	"Из избранного в Telegram": "From Telegram favorites",
	"Новинки":                  "New releases",
	" в коллекции":             " in the collection",
	"Играть всё":               "Play all",
	"Исполнители":              "Artists",
	"Настроение":               "Moods",
	"трек":                     "track",
	"трека":                    "tracks",
	"треков":                   "tracks",

	// Поиск.
	"Песня или исполнитель": "Song or artist",
	"Найти":     "Search",
	"Что ищем?": "What are we looking for?",
	"Начните набирать название или исполнителя — результаты появляются уже во время набора, по всей музыке, которую Граммофон нашёл в «Избранном» и каналах. Ничего добавлять не нужно.": "Start typing a title or an artist — results appear as you type, across all the music Gramofon found in your «Favorites» and channels. Nothing to set up.",
	"Ищем «":       "Looking for “",
	"По запросу «": "Nothing found for “",
	". Музыка ещё собирается — попробуйте через минуту": ". The music is still being collected — try again in a minute",
	"Ничего не нашли": "Nothing found",
	"Показаны первые результаты — ищем дальше…":                                                  "Showing the first results — still searching…",
	" в индексе · Enter — ещё и по всему Telegram":                                               " in the index · Enter adds Telegram-wide search",
	"Enter или «Найти» добавят глобальный поиск Telegram и поиск по тексту постов ваших каналов": "Enter or «Search» adds Telegram-wide search and search in the text of your channels' posts",
	" · собираем дальше":    " · still collecting",
	"Музыка ещё собирается": "The music is still being collected",
	"Это занимает около минуты. Если канал закрытый, его музыка недоступна.": "It takes about a minute. Closed channels' music is unavailable.",
	"Пока ничего не нашлось": "Nothing here yet",
	"Подборка собирается из музыки индекса и пополняется по мере выкачки.": "The collection grows from the indexed music as the download proceeds.",
	"Здесь пока пусто": "Nothing here yet",
	"Нажмите «⋯» у трека и выберите «В плейлист» или «В избранное».": "Press «⋯» on a track and choose «Add to playlist» or «Add to favorites».",
	"Плейлист":        "Playlist",
	"Плейлист удалён": "Playlist deleted",
	"Подборка":        "Collection",
	"История":         "History",
	"Канал":           "Channel",
	"Исполнитель":     "Artist",

	// Настройки.
	"Системная": "System",
	"Светлая":   "Light",
	"Тёмная":    "Dark",
	"«Системная» следует настройкам ОС.": "«System» follows the OS settings.",
	"Свой #RRGGBB": "Custom #RRGGBB",
	"Применить":    "Apply",
	"Акцент":       "Accent",
	"Цвет плиток, прогресса и маркеров.": "The color of tiles, progress and markers.",
	"Выкл":          "Off",
	"Все":           "All",
	"Один":          "One",
	"Внешний вид":   "Appearance",
	"Тема":          "Theme",
	"Звук":          "Sound",
	"Громкость":     "Volume",
	"Перемешивание": "Shuffle",
	"Случайный порядок без повторов: пока не прозвучит вся очередь, песня не повторится.": "Random order with no repeats: a song won't play again until the whole queue has played.",
	"Нормализация громкости": "Volume normalization",
	"Тихие треки громче, громкие тише: каналы больше не пугают скачками громкости.": "Quiet tracks louder, loud ones softer: channels stop jumping in volume.",
	"Радио": "Radio",
	"Когда очередь закончилась, она продолжается похожими треками.": "When the queue has played out, it continues with similar tracks.",
	"Включено":        "On",
	"Кэш":             "Cache",
	"Скачанные треки": "Downloaded tracks",
	"Сейчас ":         "Currently ",
	". Самые давно не звучавшие удаляются, когда место кончается.": ". The least recently played are removed when the space runs out.",
	"Очистить":        "Clear",
	"Лимит":           "Limit",
	"%d ГБ":           "%d GB",
	"%.1f ГБ":         "%.1f GB",
	"%d МБ":           "%d MB",
	"%d КБ":           "%d KB",
	"%d Б":            "%d B",
	"Ключ приложения": "App key",
	"Сменить его можно на экране входа.": "You can change it on the sign-in screen.",
	"Сменить ключ": "Change the key",
	"Аккаунт":      "Account",
	"Вход не выполнен: чтобы слушать свою музыку, войдите в Telegram.": "Not signed in: sign in to Telegram to listen to your music.",
	"Язык интерфейса": "Interface language",
	"Язык":            "Language",
	"Системный":       "System",
	"Введите цвет в виде #RRGGBB, например #FF6B4A": "Enter a color like #RRGGBB, e.g. #FF6B4A",

	// Вход.
	"Код отправлен сообщением от Telegram в вашем приложении — чат «Telegram» в списке чатов": "The code was sent as a Telegram message in your app — the «Telegram» chat in the chats list",
	"Код отправлен по SMS на ": "The code was sent by SMS to ",
	"Сейчас позвонят на ":      "You'll be called at ",
	" и продиктуют код":        " and they'll dictate the code",
	"На ":                      "A call will arrive at ",
	" поступит звонок: примите его, код — последние цифры номера":                  ": accept it — the code is the last digits of the number",
	"Вам позвонят с номера, начинающегося на %s, и сбросят. Код — %s этого номера": "You'll get a missed call from a number starting with %s. The code is the %s of that number",
	"последняя цифра": "last digit",
	"последние цифры": "last digits",
	"последних цифр":  "last digits",
	"Код для анонимного номера приходит в Fragment": "The code for an anonymous number arrives in Fragment",
	"Код отправлен на почту ":                       "The code was sent to the email ",
	"Telegram просит сначала задать почту для входа — сделайте это в официальном приложении": "Telegram asks to set up a login email first — do it in the official app",
	"Код отправлен на ":             "The code was sent to ",
	"Готовим код…":                  "Requesting the code…",
	"Откройте Telegram на телефоне": "Open Telegram on your phone",
	"Настройки → Устройства → Подключить устройство": "Settings → Devices → Link Desktop Device",
	"Наведите камеру на код и подтвердите вход":      "Point the camera at the code and confirm the sign-in",
	"Назад":                   "Back",
	"Подключаемся к Telegram": "Connecting to Telegram",
	"Шаг %d":                  "Step %d",
	"Прислать код ещё раз":    "Resend the code",
	"Отсканируйте код в приложении Telegram на телефоне": "Scan the code in the Telegram app on your phone",
	"Почти готово": "Almost done",
	"У аккаунта включена двухфакторная защита": "Two-step verification is enabled for this account",
	"Продолжить": "Continue",
	"В международном формате: +7 900 123-45-67": "International format: +7 900 123-45-67",
	"Отправить код":                             "Send the code",
	"Или по QR-коду":                            "Or a QR code",
	"Шаг 1":                                     "Step 1",
	"Telegram выдаёт каждому приложению личный ключ. Создайте его один раз на my.telegram.org и вставьте два значения — они останутся только на этом компьютере.": "Telegram gives each app its personal key. Create it once at my.telegram.org and paste the two values — they stay on this computer only.",
	"api_id — число, например 1234567":    "api_id — a number, e.g. 1234567",
	"api_hash — строка с той же страницы": "api_hash — a string from the same page",
	"Открыть my.telegram.org":             "Open my.telegram.org",
	"Позже":                               "Later",
	"Ждём ответа Telegram…":               "Waiting for Telegram…",

	// Подсказки полей ввода и тосты.
	"Введите номер телефона":                                               "Enter your phone number",
	"Не удалось отправить код: ":                                           "Failed to send the code: ",
	"Введите код":                                                          "Enter the code",
	"Вход по QR-коду не удался: ":                                          "QR sign-in failed: ",
	"Не удалось прислать код ещё раз: ":                                    "Failed to resend the code: ",
	"Введите облачный пароль":                                              "Enter the two-step password",
	"api_id — число, api_hash — строка. Оба значения — на my.telegram.org": "api_id must be a number and api_hash a string. Both come from my.telegram.org",
	"Не удалось открыть браузер: ":                                         "Failed to open the browser: ",
	"Доступна новая версия Граммофона: ":                                   "A new version of Gramofon is available: ",
	" — открыть страницу релизов можно в настройках":                       " — the releases page is linked in the settings",
	"Открыть страницу релизов":                                             "Open the releases page",
	"Горизонтальная прокрутка":                                             "Horizontal scrolling",
	"Колесо над полкой листает её вбок — или полки двигаются перетаскиванием, а колесо крутит страницу.": "The wheel pans a shelf sideways — or shelves are moved by dragging while the wheel scrolls the page.",
	"Колесо":         "Wheel",
	"Перетаскивание": "Dragging",
	"Направление перетаскивания": "Drag direction",
	"Естественное — лента следует за рукой; обратное — как полоса прокрутки.": "Natural — the shelf follows your hand; inverted — like a scrollbar.",
	"Естественное":         "Natural",
	"Обратное":             "Inverted",
	"Трансляция в профиль": "Profile broadcast",
	"Что играет, попадает во вкладку «музыка» профиля Telegram.":                                  "What's playing lands in the «music» tab of your Telegram profile.",
	"Обновляем библиотеку — подборки пополняются":                                                 "Updating the library — the shelves are filling in",
	"Сочетание работает, даже когда окно Граммофона не в фокусе.":                                 "The combination works even when Gramofon's window is out of focus.",
	"Срабатывает из любой программы, пока в фокусе окно X11-приложения — сам Граммофон подходит.": "Works from any app while an X11 app's window has focus — Gramofon itself counts.",
	"Вход по QR-коду":                         "QR code sign-in",
	"Добавить канал":                          "Add a channel",
	"Код из Telegram":                         "Code from Telegram",
	"Номер телефона":                          "Phone number",
	"Облачный пароль":                         "Cloud password",
	"Это займёт несколько секунд":             "This takes a few seconds",
	"Сразу после текущего трека":              "Right after the current track",
	"Глобальные клавиши":                      "Global keys",
	"Назначить":                               "Assign",
	"Сбросить":                                "Reset",
	"Не назначено":                            "Not assigned",
	"Пауза / играть":                          "Pause / play",
	"Нажмите сочетание клавиш…":               "Press a key combination…",
	"Например Ctrl+P, Shift+F7 или просто F9": "For example Ctrl+P, Shift+F7, or just F9",
	"Esc — отмена":                            "Esc cancels",
	"Комбинация уже занята другой программой":       "That combination is already used by another program",
	"Эта комбинация уже назначена другому действию": "That combination is already assigned to another action",
	"Не удалось найти @":                            "Couldn't find @",
	"Канал «":                                       "Channel «",
	"» добавлен в поиск":                            "» added to search",
	"»…":                                            "”…",
	"» ничего не нашлось":                           "”",
	"Не удалось получить диалоги: ":                 "Failed to load chats: ",
	"Не удалось очистить кэш: ":                     "Failed to clear the cache: ",
	"Кэш очищен":                                    "Cache cleared",
	"Показать ещё ":                                 "Show ",

	// Подборки — названия страниц настроения. Ключевые слова для поиска
	// музыки не переводятся: они соответствуют содержимому каналов.
	"Избранное":   "Favorites",
	"В дороге":    "On the road",
	"Вечеринка":   "Party",
	"Для сна":     "For sleep",
	"Тренировка":  "Workout",
	"Чилл":        "Chill",
	"Рок":         "Rock",
	"Поп":         "Pop",
	"Хип-хоп":     "Hip-hop",
	"Электроника": "Electronic",
	"Джаз и блюз": "Jazz and blues",
	"Классика":    "Classical",
	"Саундтреки":  "Soundtracks",
	"Шансон":      "Shanson",
	"Ретро":       "Retro",
}
