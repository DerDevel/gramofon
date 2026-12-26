package tgapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"gramofon/internal/brand"
	"gramofon/internal/domain"
	"gramofon/internal/jsonfile"
)

// Telegram — шлюз к настоящему Telegram через MTProto (gotd/td).
type Telegram struct {
	client  *telegram.Client
	api     *tg.Client
	updates tg.UpdateDispatcher // из обновлений нужен только результат сканирования QR

	// Refreshed вызывается, когда пришлось заново получить ссылку на файл:
	// сохраните трек, чтобы в следующий раз не искать его сообщение.
	Refreshed func(domain.Track)
}

// Connect подключается к Telegram. Сессия (ключ входа) хранится в sessionPath.
func Connect(ctx context.Context, appID int, appHash, sessionPath string) (*Telegram, error) {
	if appID == 0 || appHash == "" {
		return nil, errors.New("не указаны api_id и api_hash: их получают на my.telegram.org")
	}
	t := &Telegram{updates: tg.NewUpdateDispatcher()}
	client, err := telegram.Connect(ctx, appID, appHash, telegram.Options{
		SessionStorage: &fileSession{path: sessionPath},
		NoUpdates:      true,
		UpdateHandler:  t.updates,
		Device: telegram.DeviceConfig{
			DeviceModel:   "Gramofon", // так сессия выглядит в списке устройств Telegram
			SystemVersion: runtime.GOOS + "/" + runtime.GOARCH,
			AppVersion:    brand.Version,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("подключение к Telegram: %w", err)
	}
	t.client, t.api = client, client.API()
	return t, nil
}

func (t *Telegram) Close() error { return t.client.Close() }

func (t *Telegram) Self(ctx context.Context) (string, error) {
	status, err := t.client.Auth().Status(ctx)
	if err != nil {
		return "", err
	}
	if !status.Authorized {
		return "", ErrNotAuthorized
	}
	return displayName(status.User), nil
}

func (t *Telegram) SendCode(ctx context.Context, phone string) (CodeInfo, error) {
	sent, err := t.client.Auth().SendCode(ctx, phone, auth.SendCodeOptions{})
	if err != nil {
		return CodeInfo{}, authError(err)
	}
	info, err := codeInfo(sent)
	if err == nil && info.Hash == "" {
		err = errors.New("Telegram не прислал код") // без хеша код не проверить
	}
	if err != nil {
		return CodeInfo{}, err
	}
	return info, nil
}

// ResendCode просит код ещё раз, пока прежний не устарел: сервер отправляет
// его следующим каналом — если сообщение не дошло, обычно звонком.
func (t *Telegram) ResendCode(ctx context.Context, phone, hash string) (CodeInfo, error) {
	sent, err := t.client.Auth().ResendCode(ctx, phone, hash)
	if err != nil {
		return CodeInfo{}, authError(err)
	}
	info, err := codeInfo(sent)
	if err != nil {
		return CodeInfo{}, err
	}
	if info.Hash == "" {
		info.Hash = hash // канал сменился, а код тот же
	}
	return info, nil
}

// codeInfo разбирает ответ auth.sendCode: от канала зависит подсказка.
// Ошибка — если сервер вместо кода ответил иначе (например, вход уже выполнен
// или для номера нужен платный код).
func codeInfo(sent tg.AuthSentCodeClass) (CodeInfo, error) {
	code, ok := sent.(*tg.AuthSentCode)
	if !ok {
		return CodeInfo{}, errors.New("Telegram не прислал код")
	}
	// NextType — канал, которым сервер пришлёт код, если этот не дошёл.
	info := CodeInfo{Hash: code.PhoneCodeHash, Resend: code.NextType != nil}
	switch sent := code.Type.(type) {
	case *tg.AuthSentCodeTypeApp:
		info.Via, info.Length = CodeApp, sent.Length
	case *tg.AuthSentCodeTypeSMS:
		info.Via, info.Length = CodeSMS, sent.Length
	case *tg.AuthSentCodeTypeFirebaseSMS, *tg.AuthSentCodeTypeSMSWord, *tg.AuthSentCodeTypeSMSPhrase:
		info.Via = CodeSMS
	case *tg.AuthSentCodeTypeCall:
		info.Via, info.Length = CodeCall, sent.Length
	case *tg.AuthSentCodeTypeFlashCall:
		info.Via = CodeFlashCall
	case *tg.AuthSentCodeTypeMissedCall:
		info.Via, info.Length, info.Detail = CodeMissedCall, sent.Length, sent.Prefix
	case *tg.AuthSentCodeTypeFragmentSMS:
		info.Via, info.Length = CodeFragment, sent.Length
	case *tg.AuthSentCodeTypeEmailCode:
		info.Via, info.Length, info.Detail = CodeEmail, sent.Length, sent.EmailPattern
	case *tg.AuthSentCodeTypeSetUpEmailRequired:
		info.Via = CodeEmailSetup
	}
	return info, nil
}

func (t *Telegram) SignIn(ctx context.Context, phone, code, hash string) error {
	_, err := t.client.Auth().SignIn(ctx, phone, code, hash)
	var signUp *auth.SignUpRequired
	switch {
	case errors.Is(err, auth.ErrPasswordAuthNeeded):
		return ErrPasswordNeeded
	case errors.As(err, &signUp):
		return errors.New("этот номер не зарегистрирован в Telegram — сначала установите приложение Telegram")
	}
	return authError(err)
}

func (t *Telegram) Password(ctx context.Context, password string) error {
	_, err := t.client.Auth().Password(ctx, password)
	if errors.Is(err, auth.ErrPasswordInvalid) {
		return errors.New("неверный облачный пароль")
	}
	return authError(err)
}

func (t *Telegram) LogOut(ctx context.Context) error {
	_, err := t.client.LogOut(ctx)
	return err
}

// Dialogs — «Избранное» и диалоги пользователя: каналы, чаты и личные
// переписки — музыка бывает и там, и там.
func (t *Telegram) Dialogs(ctx context.Context) ([]domain.Source, error) {
	res, err := t.api.MessagesGetDialogs(ctx, &tg.MessagesGetDialogsRequest{Limit: 200, OffsetPeer: &tg.InputPeerEmpty{}})
	if err != nil {
		return nil, err
	}
	// С полным списком диалогов Telegram присылает messages.dialogsSlice
	// (с общим количеством), с коротким — messages.dialogs.
	var dialogs []tg.DialogClass
	var p *peers
	switch res := res.(type) {
	case *tg.MessagesDialogs:
		dialogs, p = res.Dialogs, newPeers(res.Users, res.Chats)
	case *tg.MessagesDialogsSlice:
		dialogs, p = res.Dialogs, newPeers(res.Users, res.Chats)
	default:
		return nil, fmt.Errorf("неожиданный ответ Telegram: %T", res)
	}
	// «Избранное» всегда первое — там музыка, которую пользователь сохранил сам.
	out := []domain.Source{{Kind: domain.SourceSaved, Title: "Избранное"}}
	for _, d := range dialogs {
		dialog, ok := d.(*tg.Dialog)
		if !ok {
			continue
		}
		if s, ok := p.source(dialog.Peer); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (t *Telegram) Resolve(ctx context.Context, username string) (domain.Source, error) {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	res, err := t.api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: username})
	if err != nil {
		if tgerr.Is(err, "USERNAME_NOT_OCCUPIED", "USERNAME_INVALID", "USERNAME_EMPTY") {
			return domain.Source{}, fmt.Errorf("%w: @%s не найден", ErrNotFound, username)
		}
		return domain.Source{}, err
	}
	if s, ok := newPeers(res.Users, res.Chats).source(res.Peer); ok {
		return s, nil
	}
	return domain.Source{}, ErrNotFound
}

// SearchGlobal — вкладка «Музыка» глобального поиска Telegram: сервер сам
// отбирает только музыкальные файлы (InputMessagesFilterMusic). За один
// запрос он отдаёт результаты лишь из части диалогов, поэтому страницы
// перелистываются, пока не наберётся limit.
func (t *Telegram) SearchGlobal(ctx context.Context, query string, limit int) ([]domain.Track, error) {
	req := &tg.MessagesSearchGlobalRequest{
		Q: query, Filter: &tg.InputMessagesFilterMusic{}, OffsetPeer: &tg.InputPeerEmpty{},
	}
	var out []domain.Track
	seen := map[string]bool{}
	add := func(res tg.MessagesMessagesClass) {
		for _, track := range t.tracks(res, "Поиск по Telegram") {
			if !seen[track.ID] {
				seen[track.ID] = true
				out = append(out, track)
			}
		}
	}
	for len(out) < limit {
		req.Limit = min(limit-len(out), 100)
		res, err := t.api.MessagesSearchGlobal(ctx, req)
		if err != nil {
			return out, flood(err)
		}
		page, ok := res.(*tg.MessagesMessagesSlice)
		if !ok {
			// messages.messages — последняя страница: у неё нет ссылки на следующую.
			if _, ok := res.(*tg.MessagesMessages); !ok {
				return out, fmt.Errorf("неожиданный ответ Telegram: %T", res)
			}
			add(res)
			break
		}
		add(page)
		// Следующая страница начинается после последнего сообщения этой.
		last, ok := lastMessage(page.Messages)
		if page.NextRate == 0 || !ok || last.ID == req.OffsetID {
			break
		}
		peer, havePeer := newPeers(page.Users, page.Chats).input(last.PeerID)
		if !havePeer {
			break
		}
		req.OffsetRate, req.OffsetID, req.OffsetPeer = page.NextRate, last.ID, peer
	}
	return out, nil
}

// lastMessage возвращает последнее сообщение ответа, если это обычное сообщение.
func lastMessage(messages []tg.MessageClass) (*tg.Message, bool) {
	if len(messages) == 0 {
		return nil, false
	}
	last, ok := messages[len(messages)-1].(*tg.Message)
	return last, ok && last.PeerID != nil
}

// SearchIn — поиск музыки в одном диалоге по серверу. Сервер сопоставляет
// запрос с текстом сообщения, а название и исполнитель трека живут в
// атрибутах файла и поиском не покрываются: с запросом находятся только
// посты, где они повторены подписью. Пустой запрос перечисляет музыку
// диалога; поиск по индексу — в пакете search.
func (t *Telegram) SearchIn(ctx context.Context, src domain.Source, query string, limit int) ([]domain.Track, error) {
	res, err := t.search(ctx, src, &tg.MessagesSearchRequest{
		Filter: &tg.InputMessagesFilterMusic{}, Q: query, Limit: min(max(limit, 1), 100),
	})
	if err != nil {
		if tgerr.Is(err, "CHANNEL_PRIVATE", "CHAT_ID_INVALID", "USER_IS_BLOCKED") {
			return nil, fmt.Errorf("%w: нет доступа к «%s»", ErrNotFound, src.Title)
		}
		return nil, flood(err)
	}
	return t.tracks(res, src.Title), nil
}

// MusicPage выкачивает музыку источника страницами, от новых постов к старым.
// offsetID — последнее сообщение предыдущей страницы (0 — с начала); next —
// откуда продолжать, 0 — музыка в источнике кончилась.
func (t *Telegram) MusicPage(ctx context.Context, src domain.Source, offsetID, limit int) (tracks []domain.Track, next int, err error) {
	limit = min(max(limit, 1), 100)
	res, err := t.search(ctx, src, &tg.MessagesSearchRequest{
		Filter: &tg.InputMessagesFilterMusic{}, Limit: limit, OffsetID: offsetID,
	})
	if err != nil {
		return nil, 0, flood(err)
	}
	messages, _, _ := splitMessages(res)
	if last, ok := lastMessage(messages); ok && len(messages) >= limit {
		next = last.ID
	}
	return t.tracks(res, src.Title), next, nil
}

// search обращается к диалогу. Ссылка на канал из сохранённого индекса могла
// устареть: тогда канал заново находится по имени пользователя, и запрос
// повторяется один раз.
func (t *Telegram) search(ctx context.Context, src domain.Source, req *tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error) {
	res, err := t.api.MessagesSearch(ctx, withPeer(req, src))
	if err == nil || src.Username == "" || !tgerr.Is(err, "CHANNEL_INVALID") {
		return res, err
	}
	fresh, err := t.Resolve(ctx, src.Username)
	if err != nil {
		return nil, err
	}
	return t.api.MessagesSearch(ctx, withPeer(req, fresh))
}

// withPeer дополняет запрос адресом диалога.
func withPeer(req *tg.MessagesSearchRequest, src domain.Source) *tg.MessagesSearchRequest {
	req.Peer = inputPeer(src)
	return req
}

// splitMessages расшифровывает ответ с сообщениями любого вида: короткий
// (messages.messages), постраничный (messagesSlice) и поиск по каналу,
// который всегда приходит как messages.channelMessages.
func splitMessages(res tg.MessagesMessagesClass) (messages []tg.MessageClass, users []tg.UserClass, chats []tg.ChatClass) {
	switch res := res.(type) {
	case *tg.MessagesMessages:
		return res.Messages, res.Users, res.Chats
	case *tg.MessagesMessagesSlice:
		return res.Messages, res.Users, res.Chats
	case *tg.MessagesChannelMessages:
		return res.Messages, res.Users, res.Chats
	}
	return nil, nil, nil
}

// tracks — треки из ответа; fallbackTitle — источник для сообщений, чей
// диалог в ответе не описан.
func (t *Telegram) tracks(res tg.MessagesMessagesClass, fallbackTitle string) []domain.Track {
	messages, users, chats := splitMessages(res)
	p := newPeers(users, chats)
	return tracksFromMessages(messages, p, func(peer tg.PeerClass) domain.Source {
		if s, ok := p.source(peer); ok {
			return s
		}
		return domain.Source{Title: fallbackTitle}
	})
}

func (t *Telegram) Fetch(ctx context.Context, tr domain.Track, dst io.WriterAt) error {
	err := t.download(ctx, tr, dst)
	// Ссылки на файлы живут ограниченное время: обновляем и пробуем ещё раз.
	if tgerr.Is(err, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_INVALID") {
		if fresh, ok := t.refreshReference(ctx, tr); ok {
			err = t.download(ctx, fresh, dst)
		}
	}
	return err
}

// download качает четырьмя потоками; каждая часть дописывается на своё место
// в dst, как только пришла.
func (t *Telegram) download(ctx context.Context, tr domain.Track, dst io.WriterAt) error {
	_, err := t.client.Download(&tg.InputDocumentFileLocation{
		ID: tr.DocID, AccessHash: tr.AccessHash, FileReference: tr.FileReference,
	}).
		WithSize(tr.Size).
		WithThreads(4).
		Parallel(ctx, dst)
	return err
}

// refreshReference заново ищет сообщение с треком и берёт из него свежую ссылку.
func (t *Telegram) refreshReference(ctx context.Context, tr domain.Track) (domain.Track, bool) {
	id := &tg.InputMessageID{ID: tr.MessageID}
	var res tg.MessagesMessagesClass
	var err error
	if tr.Source.Kind == domain.SourceChannel {
		res, err = t.api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{
			Channel: &tg.InputChannel{ChannelID: tr.Source.ID, AccessHash: tr.Source.AccessHash},
			ID:      []tg.InputMessageClass{id},
		})
	} else {
		res, err = t.api.MessagesGetMessages(ctx, []tg.InputMessageClass{id})
	}
	if err != nil {
		return tr, false
	}
	for _, fresh := range t.tracks(res, tr.Source.Title) {
		if fresh.DocID == tr.DocID {
			if t.Refreshed != nil {
				t.Refreshed(fresh)
			}
			return fresh, true
		}
	}
	return tr, false
}

func (t *Telegram) Thumb(ctx context.Context, tr domain.Track) ([]byte, error) {
	if tr.Thumb == "" {
		return nil, ErrNoThumb
	}
	return t.smallFile(ctx, &tg.InputDocumentFileLocation{
		ID: tr.DocID, AccessHash: tr.AccessHash, FileReference: tr.FileReference, ThumbSize: tr.Thumb,
	})
}

// SaveMusic добавляет трек во вкладку «музыка» профиля — так в профиле видно,
// что играет сейчас. Протухшая ссылка на файл обновляется, как при загрузке.
func (t *Telegram) SaveMusic(ctx context.Context, tr domain.Track) error {
	err := t.saveMusic(ctx, tr)
	if tgerr.Is(err, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_INVALID") {
		if fresh, ok := t.refreshReference(ctx, tr); ok {
			tr = fresh
			err = t.saveMusic(ctx, tr)
		}
	}
	return err
}

func (t *Telegram) saveMusic(ctx context.Context, tr domain.Track) error {
	_, err := t.api.AccountSaveMusic(ctx, &tg.AccountSaveMusicRequest{
		ID: &tg.InputDocument{ID: tr.DocID, AccessHash: tr.AccessHash, FileReference: tr.FileReference},
	})
	return err
}

// ReportListen сообщает серверу, что трек слушается, и сколько секунд он
// прозвучал накопленно с прошлого доклада — трансляция «слушает сейчас».
func (t *Telegram) ReportListen(ctx context.Context, tr domain.Track, seconds int) error {
	_, err := t.api.MessagesReportMusicListen(ctx, &tg.MessagesReportMusicListenRequest{
		ID:               &tg.InputDocument{ID: tr.DocID, AccessHash: tr.AccessHash, FileReference: tr.FileReference},
		ListenedDuration: seconds,
	})
	return err
}

// Forward пересылает трек в «Избранные сообщения» — поделиться в один клик.
// Протухшая ссылка на файл обновляется, как при загрузке.
func (t *Telegram) Forward(ctx context.Context, tr domain.Track) error {
	err := t.forward(ctx, tr)
	if tgerr.Is(err, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_INVALID") {
		if fresh, ok := t.refreshReference(ctx, tr); ok {
			tr = fresh
			err = t.forward(ctx, tr)
		}
	}
	return err
}

func (t *Telegram) forward(ctx context.Context, tr domain.Track) error {
	_, err := t.api.MessagesForwardMessages(ctx, &tg.MessagesForwardMessagesRequest{
		FromPeer: inputPeer(tr.Source),
		ID:       []int{tr.MessageID},
		RandomID: []int64{rand.Int64()},
		ToPeer:   &tg.InputPeerSelf{},
	})
	return err
}

// smallFile скачивает небольшой файл целиком — обложку или аватар — через
// загрузчик клиента: файл может лежать на другом дата-центре, и загрузчик
// сам переходит туда, а прямой запрос с того же соединения ответил бы ошибкой.
func (t *Telegram) smallFile(ctx context.Context, loc tg.InputFileLocationClass) ([]byte, error) {
	var buf bytes.Buffer
	if _, err := t.client.Download(loc).WithThreads(1).Stream(ctx, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Avatar возвращает фотографию профиля вошедшего пользователя (JPEG) или
// ErrNoAvatar. Адрес «фото участника» не нуждается в ссылке на файл.
func (t *Telegram) Avatar(ctx context.Context) ([]byte, error) {
	users, err := t.api.UsersGetUsers(ctx, []tg.InputUserClass{&tg.InputUserSelf{}})
	if err != nil {
		return nil, err
	}
	var photo *tg.UserProfilePhoto // nil, если фотографии нет
	if len(users) > 0 {
		if u, ok := users[0].(*tg.User); ok {
			photo, _ = u.Photo.(*tg.UserProfilePhoto)
		}
	}
	if photo == nil {
		return nil, ErrNoAvatar
	}
	return t.smallFile(ctx, &tg.InputPeerPhotoFileLocation{Peer: &tg.InputPeerSelf{}, PhotoID: photo.PhotoID})
}

// fileSession хранит ключ сессии в файле с правами 0600.
type fileSession struct{ path string }

func (s *fileSession) LoadSession(context.Context) ([]byte, error) {
	var data json.RawMessage
	if err := jsonfile.Read(s.path, &data); err != nil {
		if errors.Is(err, jsonfile.ErrNoFile) {
			return nil, nil
		}
		return nil, err
	}
	return data, nil
}

func (s *fileSession) StoreSession(_ context.Context, data []byte) error {
	return jsonfile.Write(s.path, json.RawMessage(data), 0o600)
}

// SessionExists сообщает, есть ли сохранённая сессия для этого файла.
func SessionExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
