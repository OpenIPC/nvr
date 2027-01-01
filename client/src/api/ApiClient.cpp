#include "api/ApiClient.h"

#include <QDate>
#include <QDateTime>
#include <QDebug>
#include <QJsonDocument>
#include <QJsonObject>
#include <QJsonArray>
#include <QNetworkReply>
#include <QNetworkRequest>
#include <QRegularExpression>
#include <QSaveFile>
#include <QSettings>
#include <QUuid>
#include <QUrl>

namespace {

// Настройки пульта PTZ по умолчанию.
//
// Половина скорости, а не полная: на скоростных поворотных камерах шаг
// при полной скорости — это уже половина прохода, и довести камеру куда
// нужно было невозможно. Оператор поднимает скорость до 100 %, если
// конкретной камере этого мало.
constexpr double kPtzSpeedDefault = 0.5;
constexpr double kPtzSpeedMin = 0.1;
constexpr int kPtzStepDefaultMs = 400;
constexpr int kPtzStepMinMs = 100;
constexpr int kPtzStepMaxMs = 1500;

/** Метка подключения: короткая и уникальная в пределах рабочего места. */
QString newConnectionId()
{
    return QUuid::createUuid().toString(QUuid::WithoutBraces).left(8);
}

/** Убирает завершающий слэш: иначе адреса склеиваются как «//api/v1». */
QString withoutTrailingSlash(const QString &value)
{
    QString result = value.trimmed();
    while (result.endsWith('/')) {
        result.chop(1);
    }
    return result;
}

/**
 * Дополняет адрес сервера портом веб-интерфейса, если порт не указан.
 *
 * API и страницы отдаёт один и тот же веб-сервер, поэтому «3001» —
 * разумное умолчание: внешний доступ обычно пробрасывают именно туда.
 */
QString normalizeServer(const QString &value)
{
    QString result = withoutTrailingSlash(value);
    if (result.isEmpty()) {
        return result;
    }
    if (!result.startsWith(QLatin1String("http://")) && !result.startsWith(QLatin1String("https://"))) {
        result.prepend(QLatin1String("http://"));
    }

    const QUrl url(result);
    if (url.port() == -1) {
        result += QLatin1String(":3001");
    }
    return result;
}

} // namespace

ApiClient::ApiClient(QObject *parent)
    : QObject(parent)
{
    loadProfile();
}

void ApiClient::setBusy(bool value)
{
    if (m_busy == value) {
        return;
    }
    m_busy = value;
    emit busyChanged();
}

void ApiClient::setError(const QString &message)
{
    m_lastError = message;
    emit lastErrorChanged();
}

void ApiClient::loadProfile()
{
    // Настройки храним локально: адреса серверов у каждого рабочего места
    // свои, и держать их на сервере было бы лишней связностью.
    loadConnections();

    // Токен живёт сутки. Если он просрочен, входим сохранёнными данными,
    // а не показываем форму входа: без этого оператору пришлось бы заново
    // заводить сервер (см. reauthenticate).
    restoreSession();
}

void ApiClient::loadConnections()
{
    QSettings settings;
    m_connections.clear();
    m_activeId.clear();

    const QJsonArray list = QJsonDocument::fromJson(
        settings.value(QStringLiteral("connections/list")).toByteArray()).array();
    for (const QJsonValue &value : list) {
        const QJsonObject item = value.toObject();
        Connection c;
        c.id = item.value(QStringLiteral("id")).toString();
        if (c.id.isEmpty()) {
            c.id = newConnectionId();
        }
        c.name = item.value(QStringLiteral("name")).toString();
        c.url = item.value(QStringLiteral("url")).toString();
        c.user = item.value(QStringLiteral("user")).toString();
        c.password = item.value(QStringLiteral("password")).toString();
        c.token = item.value(QStringLiteral("token")).toString();
        c.mediaHost = item.value(QStringLiteral("media_host")).toString();
        c.mediaPort = item.value(QStringLiteral("media_port")).toInt(9784);
        c.mediaUser = item.value(QStringLiteral("media_user")).toString();
        c.mediaPassword = item.value(QStringLiteral("media_password")).toString();
        if (c.mediaHost.isEmpty() && !c.url.isEmpty()) {
            // Умолчание для медиасервера — тот же хост, что и у сервера:
            // обычно RTSP-прокси и веб-интерфейс живут на одной машине.
            c.mediaHost = QUrl(c.url).host();
        }
        m_connections.append(c);
    }

    // Прежняя версия хранила один сервер отдельными ключами: переносим его
    // в список, иначе после обновления клиента стена осталась бы без камер.
    if (m_connections.isEmpty()) {
        const QString legacyUrl = settings.value(QStringLiteral("server/url")).toString();
        if (!legacyUrl.isEmpty()) {
            Connection c;
            c.id = newConnectionId();
            c.url = withoutTrailingSlash(legacyUrl);
            c.user = settings.value(QStringLiteral("auth/user")).toString();
            c.password = settings.value(QStringLiteral("auth/password")).toString();
            c.token = settings.value(QStringLiteral("auth/token")).toString();
            c.mediaHost = settings.value(QStringLiteral("media/host")).toString();
            c.mediaPort = settings.value(QStringLiteral("media/port"), 9784).toInt();
            c.mediaUser = settings.value(QStringLiteral("media/user")).toString();
            c.mediaPassword = settings.value(QStringLiteral("media/password")).toString();
            if (c.mediaHost.isEmpty() && !c.url.isEmpty()) {
                c.mediaHost = QUrl(c.url).host();
            }
            m_connections.append(c);

            for (const char *key : {"server/url", "auth/token", "auth/password", "auth/user",
                                    "media/host", "media/port", "media/user", "media/password"}) {
                settings.remove(QString::fromLatin1(key));
            }
            m_activeId = c.id;
            storeConnections();
        }
    }

    // Список может быть пуст — тогда держим пустую заготовку: форма входа
    // заполнит её, а остальной код всегда видит хотя бы одно подключение.
    if (m_connections.isEmpty()) {
        Connection c;
        c.id = newConnectionId();
        m_connections.append(c);
    }

    const QString saved = settings.value(QStringLiteral("connections/active")).toString();
    if (connection(saved) == nullptr) {
        m_activeId = m_connections.first().id;
    } else {
        m_activeId = saved;
    }

    rebuildCameras();
}

void ApiClient::storeConnections()
{
    QJsonArray list;
    for (const Connection &c : m_connections) {
        // Пустую заготовку не сохраняем: незаполненный сервер в списке
        // выглядел бы как настоящий, но не работал бы.
        if (c.url.isEmpty()) {
            continue;
        }
        QJsonObject item;
        item.insert(QStringLiteral("id"), c.id);
        item.insert(QStringLiteral("name"), c.name);
        item.insert(QStringLiteral("url"), c.url);
        item.insert(QStringLiteral("user"), c.user);
        item.insert(QStringLiteral("password"), c.password);
        item.insert(QStringLiteral("token"), c.token);
        item.insert(QStringLiteral("media_host"), c.mediaHost);
        item.insert(QStringLiteral("media_port"), c.mediaPort);
        item.insert(QStringLiteral("media_user"), c.mediaUser);
        item.insert(QStringLiteral("media_password"), c.mediaPassword);
        list.append(item);
    }

    QSettings settings;
    settings.setValue(QStringLiteral("connections/list"),
                      QJsonDocument(list).toJson(QJsonDocument::Compact));
    settings.setValue(QStringLiteral("connections/active"), m_activeId);
}

void ApiClient::rebuildCameras()
{
    m_cameras.clear();
    const bool several = m_connections.size() > 1;
    for (const Connection &c : m_connections) {
        for (const QVariant &value : c.cameras) {
            QVariantMap item = value.toMap();
            const QString cameraId = item.value(QStringLiteral("id")).toString();
            item.insert(QStringLiteral("key"), makeKey(c.id, cameraId));
            item.insert(QStringLiteral("server"), c.id);
            item.insert(QStringLiteral("serverName"), c.title());
            // При нескольких серверах подпись включает сервер: две камеры
            // «Вход» с разных объектов иначе не различить.
            const QString name = item.value(QStringLiteral("name")).toString();
            item.insert(QStringLiteral("title"),
                        several ? QStringLiteral("%1 — %2").arg(name, c.title()) : name);
            m_cameras.append(item);
        }
    }
}

ApiClient::Connection *ApiClient::connection(const QString &id)
{
    for (Connection &c : m_connections) {
        if (c.id == id) {
            return &c;
        }
    }
    return nullptr;
}

const ApiClient::Connection *ApiClient::connection(const QString &id) const
{
    for (const Connection &c : m_connections) {
        if (c.id == id) {
            return &c;
        }
    }
    return nullptr;
}

ApiClient::Connection &ApiClient::active()
{
    // Пустая заготовка есть всегда (см. loadConnections), поэтому здесь
    // нечего проверять; если список всё же пуст, заводим его.
    if (m_connections.isEmpty()) {
        Connection c;
        c.id = newConnectionId();
        m_connections.append(c);
        m_activeId = c.id;
    }
    Connection *c = connection(m_activeId);
    return c ? *c : m_connections.first();
}

const ApiClient::Connection &ApiClient::active() const
{
    for (const Connection &c : m_connections) {
        if (c.id == m_activeId) {
            return c;
        }
    }
    return m_connections.first();
}

QString ApiClient::cameraOfKey(const QString &cameraKey)
{
    const int bar = cameraKey.indexOf(QLatin1Char('|'));
    return bar >= 0 ? cameraKey.mid(bar + 1) : cameraKey;
}

QString ApiClient::connectionIdOfKey(const QString &cameraKey) const
{
    const int bar = cameraKey.indexOf(QLatin1Char('|'));
    // Голый идентификатор — из раскладки прежней версии: он про активное
    // подключение.
    return bar > 0 ? cameraKey.left(bar) : m_activeId;
}

QString ApiClient::makeKey(const QString &connectionId, const QString &cameraId)
{
    return connectionId + QLatin1Char('|') + cameraId;
}

ApiClient::Connection *ApiClient::connectionOfKey(const QString &cameraKey)
{
    Connection *c = connection(connectionIdOfKey(cameraKey));
    return c ? c : &active();
}

const ApiClient::Connection *ApiClient::connectionOfKey(const QString &cameraKey) const
{
    const Connection *c = connection(connectionIdOfKey(cameraKey));
    return c ? c : &active();
}

bool ApiClient::authenticated() const
{
    for (const Connection &c : m_connections) {
        if (c.authenticated()) {
            return true;
        }
    }
    return false;
}

QString ApiClient::userName() const
{
    return active().user;
}

QString ApiClient::savedLogin() const
{
    return active().user;
}

QString ApiClient::serverUrl() const
{
    return active().url;
}

QString ApiClient::accessToken() const
{
    return active().token;
}

QString ApiClient::mediaServerHost() const
{
    return active().mediaHost;
}

int ApiClient::mediaServerPort() const
{
    return active().mediaPort;
}

QVariantList ApiClient::connections() const
{
    QVariantList list;
    for (const Connection &c : m_connections) {
        if (c.url.isEmpty()) {
            continue;
        }
        QVariantMap item;
        item.insert(QStringLiteral("id"), c.id);
        item.insert(QStringLiteral("name"), c.title());
        item.insert(QStringLiteral("url"), c.url);
        item.insert(QStringLiteral("user"), c.user);
        item.insert(QStringLiteral("authenticated"), c.authenticated());
        item.insert(QStringLiteral("cameras"), c.cameras.size());
        item.insert(QStringLiteral("active"), c.id == m_activeId);
        list.append(item);
    }
    return list;
}

QStringList ApiClient::authenticatedConnections() const
{
    QStringList ids;
    for (const Connection &c : m_connections) {
        if (c.authenticated() && !c.url.isEmpty()) {
            ids.append(c.id);
        }
    }
    return ids;
}

QString ApiClient::addConnectionEntry(const QString &name, const QString &server,
                                      const QString &user, const QString &password)
{
    const QString normalized = normalizeServer(server);

    Connection c;
    c.id = newConnectionId();
    c.name = name.trimmed();
    c.url = normalized;
    c.user = user;
    c.password = password;
    c.mediaHost = QUrl(normalized).host();

    // Незаполненную заготовку (первый запуск) занимаем, а не добавляем
    // рядом: иначе в списке оказался бы пустой сервер.
    for (int i = 0; i < m_connections.size(); ++i) {
        if (m_connections.at(i).url.isEmpty()) {
            m_connections[i] = c;
            storeConnections();
            rebuildCameras();
            emit connectionsChanged();
            return c.id;
        }
    }

    m_connections.append(c);
    storeConnections();
    rebuildCameras();
    emit connectionsChanged();
    return c.id;
}

void ApiClient::startLogin(const QString &connectionId, const QString &user,
                           const QString &password)
{
    Connection *c = connection(connectionId);
    if (!c) {
        return;
    }
    if (c->url.isEmpty() || user.isEmpty() || password.isEmpty()) {
        setError(tr("Заполните адрес сервера, логин и пароль"));
        return;
    }

    c->user = user;
    c->password = password;
    setError(QString());
    setBusy(true);

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/auth/login")));
    request.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/json"));

    QJsonObject body;
    body.insert(QStringLiteral("username"), user);
    body.insert(QStringLiteral("password"), password);

    QNetworkReply *reply = m_net.post(request, QJsonDocument(body).toJson());
    connect(reply, &QNetworkReply::finished, this, [this, reply, connectionId, user, password]() {
        reply->deleteLater();
        setBusy(false);
        // Попытка входа завершена — разрешаем следующую, в том числе
        // повторную после отказа 401.
        m_reloginInFlight.insert(connectionId, false);

        Connection *conn = connection(connectionId);
        if (!conn) {
            return;
        }

        if (reply->error() != QNetworkReply::NoError) {
            // Сервер отвечает понятной причиной («неверный пароль»),
            // поэтому показываем её, а не общее «ошибка сети».
            const QJsonDocument doc = QJsonDocument::fromJson(reply->readAll());
            const QString serverError = doc.object().value(QStringLiteral("error")).toString();
            setError(serverError.isEmpty() ? reply->errorString() : serverError);
            return;
        }

        const QString token = QJsonDocument::fromJson(reply->readAll())
                                  .object().value(QStringLiteral("token")).toString();
        if (token.isEmpty()) {
            setError(tr("Сервер не вернул токен доступа"));
            return;
        }

        conn->token = token;
        conn->user = user;
        // Учётные данные храним для автоматического входа, когда истечёт
        // токен: пароль открытым текстом — осознанный выбор, без него
        // пришлось бы заново заводить сервер.
        conn->password = password;
        if (conn->mediaHost.isEmpty()) {
            conn->mediaHost = QUrl(conn->url).host();
        }
        storeConnections();

        emit serverChanged();
        emit authenticatedChanged();
        emit userChanged();
        emit connectionsChanged();

        refreshPermissionsFor(connectionId);
        loadCamerasFor(connectionId);
        if (connectionId == m_activeId) {
            refreshPlans();
        }
    });
}

void ApiClient::login(const QString &server, const QString &user, const QString &password)
{
    const QString normalized = normalizeServer(server);
    if (normalized.isEmpty() || user.isEmpty() || password.isEmpty()) {
        setError(tr("Заполните адрес сервера, логин и пароль"));
        return;
    }

    // Тот же сервер уже есть в списке — входим в него, а не заводим второй
    // такой же: иначе в списке копились бы дубликаты.
    QString id;
    for (const Connection &c : m_connections) {
        if (!c.url.isEmpty() && c.url == normalized) {
            id = c.id;
            break;
        }
    }
    if (id.isEmpty()) {
        id = addConnectionEntry(QString(), normalized, user, password);
    }

    if (m_activeId != id) {
        m_activeId = id;
        storeConnections();
        emit connectionsChanged();
        emit serverChanged();
        refreshPlans();
    }

    startLogin(id, user, password);
}

void ApiClient::addConnection(const QString &name, const QString &server,
                              const QString &user, const QString &password)
{
    const QString normalized = normalizeServer(server);
    if (normalized.isEmpty() || user.isEmpty() || password.isEmpty()) {
        setError(tr("Заполните адрес сервера, логин и пароль"));
        return;
    }

    // Сервер с таким адресом уже есть — просто входим в него.
    for (const Connection &c : m_connections) {
        if (!c.url.isEmpty() && c.url == normalized) {
            startLogin(c.id, user, password);
            return;
        }
    }

    const QString id = addConnectionEntry(name, normalized, user, password);
    if (m_activeId.isEmpty() || active().url.isEmpty()) {
        activateConnection(id);
    }
    startLogin(id, user, password);
}

void ApiClient::activateConnection(const QString &id)
{
    if (id.isEmpty() || id == m_activeId || connection(id) == nullptr) {
        return;
    }
    m_activeId = id;
    storeConnections();

    // Планы и точки принадлежат серверу: чужие на экране остаться не должны.
    m_plans.clear();
    m_currentPlanId.clear();
    m_currentPlanName.clear();
    m_planPoints.clear();
    m_planHasImage = false;
    m_planError.clear();

    emit connectionsChanged();
    emit serverChanged();
    emit userChanged();
    emit plansChanged();
    emit planChanged();

    if (active().authenticated()) {
        refreshPlans();
    }
}

void ApiClient::removeConnection(const QString &id)
{
    const Connection *found = connection(id);
    if (!found || found->url.isEmpty()) {
        return;
    }

    for (int i = 0; i < m_connections.size(); ++i) {
        if (m_connections.at(i).id == id) {
            m_connections.removeAt(i);
            break;
        }
    }

    if (m_connections.isEmpty()) {
        Connection c;
        c.id = newConnectionId();
        m_connections.append(c);
    }
    if (m_activeId == id) {
        m_activeId = m_connections.first().id;
    }

    storeConnections();
    rebuildCameras();

    emit connectionsChanged();
    emit camerasChanged();
    emit authenticatedChanged();
    emit serverChanged();
    emit userChanged();
    emit streamsChanged();
}

void ApiClient::setMediaServer(const QString &host, int rtspPort,
                               const QString &user, const QString &password)
{
    Connection &c = active();
    c.mediaHost = host.trimmed();
    c.mediaPort = rtspPort > 0 ? rtspPort : 9784;
    c.mediaUser = user;
    c.mediaPassword = password;
    storeConnections();
    emit serverChanged();
}

void ApiClient::logout()
{
    // Выход касается только активного подключения: остальные серверы
    // продолжают работать, иначе одно нажатие закрывало бы всю стену.
    Connection &c = active();
    c.token.clear();
    c.permissions.clear();
    c.cameras.clear();
    // Адреса потоков содержат учётные данные: после выхода их нужно забыть.
    c.mainUrls.clear();
    c.subUrls.clear();
    c.cameraErrors.clear();
    // Пароль забываем: выход — осознанное действие, и автоматически
    // входить обратно после него не нужно. Логин остаётся.
    c.password.clear();

    // Раскладка стен остаётся, а вот чужие схемы этажей — нет: следующий
    // пользователь входит со своими правами и своим списком планов.
    m_plans.clear();
    m_currentPlanId.clear();
    m_currentPlanName.clear();
    m_planPoints.clear();
    m_planHasImage = false;
    m_planError.clear();

    // Пульт PTZ тоже закрываем: пресеты принадлежат учётной записи.
    m_ptzPresets.clear();
    m_ptzError.clear();

    storeConnections();
    rebuildCameras();

    emit connectionsChanged();
    emit authenticatedChanged();
    emit userChanged();
    emit camerasChanged();
    emit streamsChanged();
    emit plansChanged();
    emit planChanged();
    emit ptzChanged();
}


bool ApiClient::tokenExpired(const QString &token)
{
    // Разбираем payload сами, без проверки подписи: подпись проверяет
    // сервер, а нам нужно лишь не отправлять заведомо просроченный токен.
    // Всё непонятное считаем просроченным — лишний вход безвреден, а
    // запрос с мёртвым токеном даёт отказ.
    const QList<QByteArray> parts = token.toUtf8().split('.');
    if (parts.size() < 2) {
        return true;
    }

    QByteArray payload = parts.at(1);
    // base64url отличается от обычного base64 алфавитом и тем, что
    // выравнивание символами «=» в токен не пишется.
    payload.replace('-', '+');
    payload.replace('_', '/');
    while (payload.size() % 4 != 0) {
        payload.append('=');
    }

    const QJsonObject body = QJsonDocument::fromJson(QByteArray::fromBase64(payload)).object();
    const double exp = body.value(QStringLiteral("exp")).toDouble();
    if (exp <= 0) {
        return true;
    }
    // Минута запаса: если срок истекает вот-вот, входим сразу, а не ждём
    // отказа первого запроса.
    return QDateTime::currentSecsSinceEpoch() >= static_cast<qint64>(exp) - 60;
}

void ApiClient::restoreSession()
{
    QStringList ready;
    QStringList needLogin;
    for (const Connection &c : m_connections) {
        if (c.url.isEmpty()) {
            continue;
        }
        if (!c.token.isEmpty() && !tokenExpired(c.token)) {
            ready.append(c.id);
        } else if (!c.user.isEmpty() && !c.password.isEmpty()) {
            needLogin.append(c.id);
        }
    }

    if (!ready.isEmpty()) {
        emit authenticatedChanged();
        for (const QString &id : ready) {
            loadCamerasFor(id);
            if (id == m_activeId) {
                refreshPermissionsFor(id);
            }
        }
        refreshPlans();
    }
    for (const QString &id : needLogin) {
        reauthenticate(id);
    }
    if (ready.isEmpty() && needLogin.isEmpty()) {
        emit authenticatedChanged();
    }
}

void ApiClient::reauthenticate(const QString &connectionId)
{
    if (m_reloginInFlight.value(connectionId, false)) {
        return;
    }
    Connection *c = connection(connectionId);
    if (!c) {
        return;
    }
    if (c->url.isEmpty() || c->user.isEmpty() || c->password.isEmpty()) {
        // Входить нечем: приложение покажет форму входа. Сервер из списка
        // удалять не нужно — адрес и логин по-прежнему верны.
        c->token.clear();
        storeConnections();
        emit authenticatedChanged();
        return;
    }

    m_reloginInFlight.insert(connectionId, true);
    // Вход тот же, что и по кнопке: он сохранит новый токен и обновит
    // камеры с планами.
    startLogin(connectionId, c->user, c->password);
}

void ApiClient::handleReply(QNetworkReply *reply,
                            const std::function<void(const QJsonDocument &)> &done,
                            const QString &connectionId)
{
    reply->deleteLater();

    if (reply->error() != QNetworkReply::NoError) {
        // 401 — токен больше не принимается: истёк срок или его отозвали.
        // Пробуем войти сохранёнными данными, чтобы оператор не видел
        // отказа там, где виноват только срок сессии.
        const int status = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
        const Connection *c = connection(connectionId);
        if (status == 401 && c && !c->user.isEmpty() && !c->password.isEmpty()) {
            setError(tr("Срок сессии истёк — выполняется повторный вход"));
            reauthenticate(connectionId);
            return;
        }
        setError(reply->errorString());
        return;
    }
    done(QJsonDocument::fromJson(reply->readAll()));
}

void ApiClient::refreshCameras()
{
    QStringList ids;
    for (const Connection &c : m_connections) {
        if (c.authenticated() && !c.url.isEmpty()) {
            ids.append(c.id);
        }
    }
    if (ids.isEmpty()) {
        return;
    }

    setBusy(true);
    // Права обновляем у активного подключения: их могли изменить, пока
    // клиент работал, а показываем мы именно его настройки.
    refreshPermissionsFor(m_activeId);
    for (const QString &id : ids) {
        loadCamerasFor(id);
    }
}

void ApiClient::refreshPermissionsFor(const QString &connectionId)
{
    Connection *c = connection(connectionId);
    if (!c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/auth/me")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply, connectionId]() {
        handleReply(reply, [this, connectionId](const QJsonDocument &doc) {
            Connection *conn = connection(connectionId);
            if (!conn) {
                return;
            }
            conn->permissions.clear();
            const QJsonObject perms = doc.object().value(QStringLiteral("permissions")).toObject();
            for (auto it = perms.begin(); it != perms.end(); ++it) {
                if (it.value().toBool()) {
                    conn->permissions.append(it.key());
                }
            }
            emit userChanged();
            emit connectionsChanged();
        }, connectionId);
    });
}

void ApiClient::loadCamerasFor(const QString &connectionId)
{
    Connection *c = connection(connectionId);
    if (!c || c->token.isEmpty() || c->url.isEmpty()) {
        setBusy(false);
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras?page_size=500")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply, connectionId]() {
        setBusy(false);
        handleReply(reply, [this, connectionId](const QJsonDocument &doc) {
            Connection *conn = connection(connectionId);
            if (!conn) {
                return;
            }
            conn->cameras.clear();
            const QJsonArray list = doc.array();
            for (const QJsonValue &value : list) {
                const QJsonObject camera = value.toObject();
                QVariantMap item;
                item.insert(QStringLiteral("id"), camera.value(QStringLiteral("id")).toString());
                item.insert(QStringLiteral("name"), camera.value(QStringLiteral("name")).toString());
                item.insert(QStringLiteral("ip"), camera.value(QStringLiteral("ip")).toString());
                item.insert(QStringLiteral("ptz"), camera.value(QStringLiteral("ptz")).toBool());
                conn->cameras.append(item);
            }
            rebuildCameras();
            emit camerasChanged();
            emit connectionsChanged();
        }, connectionId);
    });
}


bool ApiClient::can(const QString &permission, const QString &cameraKey) const
{
    // Администратор получает пустой список прав: у него доступно всё.
    // Пустой список у обычной учётной записи означал бы «ничего», но
    // таких учётных записей сервер не создаёт (права выдаются ролью).
    const Connection *c = cameraKey.isEmpty() ? &active() : connectionOfKey(cameraKey);
    if (!c) {
        return false;
    }
    if (c->permissions.isEmpty()) {
        return true;
    }
    return c->permissions.contains(permission);
}

void ApiClient::prepareStream(const QString &cameraKey)
{
    if (cameraKey.isEmpty()) {
        return;
    }
    Connection *c = connectionOfKey(cameraKey);
    if (!c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }
    const QString cameraId = cameraOfKey(cameraKey);
    // Адрес уже известен — второй раз не спрашиваем: ячейка может
    // перерисовываться часто, а список камер большой.
    if (c->subUrls.contains(cameraId)) {
        return;
    }

    const QString connectionId = c->id;
    QNetworkRequest request(QUrl(c->url
        + QStringLiteral("/api/v1/cameras/") + cameraId + QStringLiteral("/client-stream")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply, connectionId, cameraId]() {
        reply->deleteLater();

        Connection *conn = connection(connectionId);
        if (!conn) {
            return;
        }

        // Ошибку тут не показываем: ячейка останется на адресе по
        // умолчанию (он тоже рабочий) либо покажет снимок кадра. А вот
        // текст причины полезен в отчёте, если поток не пойдёт.
        if (reply->error() != QNetworkReply::NoError) {
            const int status = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
            // 404 — камеры на сервере больше нет (её удалили, а в раскладке
            // она осталась). Пишем это словами: иначе ячейка просто чёрная.
            conn->cameraErrors.insert(cameraId, status == 404
                                      ? tr("Камера не найдена на сервере")
                                      : reply->errorString());
            emit streamsChanged();
            qWarning("Не удалось получить параметры потока камеры %s: %s",
                     qPrintable(cameraId), qPrintable(reply->errorString()));
            return;
        }

        // Камера ответила — прошлые отказы по ней больше неактуальны.
        conn->cameraErrors.remove(cameraId);

        const QJsonObject info = QJsonDocument::fromJson(reply->readAll()).object();
        const QString user = info.value(QStringLiteral("username")).toString();
        const QString password = info.value(QStringLiteral("password")).toString();
        const int port = info.value(QStringLiteral("port")).toInt(conn->mediaPort);

        // Хост берём из настроек, а не из ответа: сервер видит себя
        // как «localhost», а клиенту нужен адрес, по которому он сам до
        // него добрался.
        const QString host = conn->mediaHost.isEmpty()
            ? info.value(QStringLiteral("server_ip")).toString()
            : conn->mediaHost;

        const QString credentials = user.isEmpty()
            ? QString()
            : QStringLiteral("%1:%2@")
                  .arg(QString::fromUtf8(QUrl::toPercentEncoding(user)),
                       QString::fromUtf8(QUrl::toPercentEncoding(password)));

        const auto buildUrl = [&](const QString &path) {
            return QStringLiteral("rtsp://%1%2:%3%4")
                .arg(credentials, host)
                .arg(port)
                .arg(path);
        };

        const QString mainPath = info.value(QStringLiteral("main_path")).toString();
        const QString subPath = info.value(QStringLiteral("sub_path")).toString();

        if (!mainPath.isEmpty()) {
            conn->mainUrls.insert(cameraId, buildUrl(mainPath));
        }
        if (!subPath.isEmpty()) {
            conn->subUrls.insert(cameraId, buildUrl(subPath));
        }

        ++m_streamsRevision;
        emit streamsChanged();
    });
}

void ApiClient::setPlanBusy(bool value)
{
    if (m_planBusy == value) {
        return;
    }
    m_planBusy = value;
    emit planBusyChanged();
}

void ApiClient::refreshPlans()
{
    if (active().token.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(active().url + QStringLiteral("/api/v1/acs/plans")));
    request.setRawHeader("Authorization", "Bearer " + active().token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();
        if (reply->error() != QNetworkReply::NoError) {
            // Пустой список вместо ошибки: у учётной записи без права на
            // планы запрос откажет, и это нормальная ситуация, а не сбой.
            // Подробность уходит в журнал — по ней разбираются с правами.
            qWarning("Не удалось получить список планов: %s", qPrintable(reply->errorString()));
            m_plans.clear();
            emit plansChanged();
            return;
        }

        const QJsonArray list = QJsonDocument::fromJson(reply->readAll()).array();
        m_plans.clear();
        for (const QJsonValue &value : list) {
            const QJsonObject plan = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("id"), plan.value(QStringLiteral("id")).toString());
            item.insert(QStringLiteral("name"), plan.value(QStringLiteral("name")).toString());
            item.insert(QStringLiteral("description"),
                        plan.value(QStringLiteral("description")).toString());
            // Подложки может не быть: план заводят и до появления схемы.
            // Признак нужен списку, чтобы помечать такие планы словами.
            item.insert(QStringLiteral("hasImage"),
                        !plan.value(QStringLiteral("image_path")).toString().isEmpty());
            m_plans.append(item);
        }
        emit plansChanged();
    });
}

void ApiClient::openPlan(const QString &planId)
{
    if (planId.isEmpty() || active().token.isEmpty()) {
        return;
    }

    setPlanBusy(true);

    QNetworkRequest request(QUrl(active().url
        + QStringLiteral("/api/v1/acs/plans/") + planId));
    request.setRawHeader("Authorization", "Bearer " + active().token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply, planId]() {
        reply->deleteLater();
        setPlanBusy(false);

        if (reply->error() != QNetworkReply::NoError) {
            // Текст ошибки читаем из тела: сервер отвечает причиной
            // («план не найден», «требуется авторизация»), и она понятнее
            // общего «сеть недоступна».
            const QJsonDocument doc = QJsonDocument::fromJson(reply->readAll());
            const QString serverError = doc.object().value(QStringLiteral("error")).toString();
            m_planError = serverError.isEmpty() ? reply->errorString() : serverError;
            m_currentPlanId = planId;
            m_currentPlanName.clear();
            m_planPoints.clear();
            m_planHasImage = false;
            emit planChanged();
            return;
        }

        const QJsonObject plan = QJsonDocument::fromJson(reply->readAll()).object();

        m_planError.clear();
        m_currentPlanId = plan.value(QStringLiteral("id")).toString(planId);
        m_currentPlanName = plan.value(QStringLiteral("name")).toString();
        m_planHasImage = !plan.value(QStringLiteral("image_path")).toString().isEmpty();

        m_planPoints.clear();
        const QJsonArray points = plan.value(QStringLiteral("points")).toArray();
        for (const QJsonValue &value : points) {
            const QJsonObject point = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("id"), point.value(QStringLiteral("id")).toString());
            item.insert(QStringLiteral("kind"), point.value(QStringLiteral("kind")).toString());
            // Идентификатор устройства — по нему метка камеры открывает
            // поток. Пусто у точки, чьё устройство удалили: такую метку
            // показываем серой и не даём нажать.
            item.insert(QStringLiteral("deviceId"),
                        point.value(QStringLiteral("device_id")).toString());
            item.insert(QStringLiteral("deviceName"),
                        point.value(QStringLiteral("device_name")).toString());
            item.insert(QStringLiteral("label"), point.value(QStringLiteral("label")).toString());
            // Координаты — доли от размера подложки (0..1). В пиксели их
            // пересчитывает интерфейс: тогда схема не «съезжает» при
            // замене снимка этажа на другой размер.
            item.insert(QStringLiteral("x"), point.value(QStringLiteral("x")).toDouble());
            item.insert(QStringLiteral("y"), point.value(QStringLiteral("y")).toDouble());
            item.insert(QStringLiteral("rotation"),
                        point.value(QStringLiteral("rotation")).toInt());
            item.insert(QStringLiteral("online"), point.value(QStringLiteral("online")).toBool());
            item.insert(QStringLiteral("statusText"),
                        point.value(QStringLiteral("status_text")).toString());
            item.insert(QStringLiteral("missing"),
                        point.value(QStringLiteral("missing")).toBool());
            m_planPoints.append(item);
        }

        emit planChanged();
    });
}

QString ApiClient::planImageUrl(const QString &planId) const
{
    if (planId.isEmpty() || active().url.isEmpty()) {
        return QString();
    }
    return QStringLiteral("%1/api/v1/acs/plans/%2/image?token=%3")
        .arg(active().url, planId, active().token);
}

void ApiClient::refreshCameraAudio(const QString &cameraKey)
{
    if (cameraKey.isEmpty()) {
        return;
    }
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (!c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/audio")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();
        m_cameraAudio.clear();

        if (reply->error() != QNetworkReply::NoError) {
            const int status = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
            m_audioError = status == 404
                ? tr("Камера не найдена на сервере")
                : tr("Настройки звука недоступны (код %1)").arg(status);
            qWarning("Не удалось прочитать настройки звука: %s", qPrintable(reply->errorString()));
            emit cameraAudioChanged();
            return;
        }

        m_audioError.clear();

        const QJsonObject object = QJsonDocument::fromJson(reply->readAll()).object();
        m_cameraAudio.insert(QStringLiteral("hasMicrophone"),
                             object.value(QStringLiteral("has_microphone")).toBool());
        m_cameraAudio.insert(QStringLiteral("micEnabled"),
                             object.value(QStringLiteral("enabled")).toBool());
        m_cameraAudio.insert(QStringLiteral("speakerEnabled"),
                             object.value(QStringLiteral("speaker_enabled")).toBool());
        emit cameraAudioChanged();
    });
}

void ApiClient::talkStart(const QString &cameraKey)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/audio/talk/start")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());
    request.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/json"));

    // 8 кГц и G.711 — то, что камеры принимают в обратном канале. Сервер
    // сам кодирует PCM в выбранный кодек, клиент отдаёт сырой поток.
    const QJsonObject body{
        {QStringLiteral("sample_rate"), 8000},
        {QStringLiteral("codec"), QStringLiteral("g711")},
    };

    QNetworkReply *reply = m_net.post(request, QJsonDocument(body).toJson(QJsonDocument::Compact));
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        if (reply->error() != QNetworkReply::NoError) {
            const QJsonObject object = QJsonDocument::fromJson(reply->readAll()).object();
            const QString message = object.value(QStringLiteral("error")).toString();
            m_talkActive = false;
            m_talkError = message.isEmpty() ? reply->errorString() : message;
            emit talkChanged();
            return;
        }

        m_talkActive = true;
        m_talkError.clear();
        emit talkChanged();
    });
}

void ApiClient::talkStop(const QString &cameraKey)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    m_talkActive = false;
    emit talkChanged();

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/audio/talk/stop")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());
    request.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/json"));

    // Ответ ждём только для журнала: остановка разговора важна сама по
    // себе, и ждать её окончания перед закрытием микрофона незачем.
    QNetworkReply *reply = m_net.post(request, QByteArrayLiteral("{}"));
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();
        if (reply->error() != QNetworkReply::NoError) {
            qWarning("Не удалось завершить разговор: %s", qPrintable(reply->errorString()));
        }
    });
}

void ApiClient::talkSendChunk(const QString &cameraKey, const QByteArray &pcm)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (!m_talkActive || cameraKey.isEmpty() || pcm.isEmpty() || !c || c->token.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/audio/talk/chunk")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());
    request.setHeader(QNetworkRequest::ContentTypeHeader,
                      QStringLiteral("application/octet-stream"));

    // Чанк уходит и забывается: звук — поток, ждать ответа на каждую порцию
    // значило бы накапливать задержку.
    QNetworkReply *reply = m_net.post(request, pcm);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();
        if (reply->error() == QNetworkReply::NoError) {
            return;
        }

        const QJsonObject object = QJsonDocument::fromJson(reply->readAll()).object();
        const QString message = object.value(QStringLiteral("error")).toString();
        const QString reason = message.isEmpty() ? reply->errorString() : message;
        qWarning("Порция звука не доставлена: %s", qPrintable(reason));

        // Разговор оборвался на сервере: камера не приняла обратный канал
        // или публикация звука упала. Молчать об этом нельзя — оператор
        // продолжал бы говорить в пустоту, поэтому разговор закрываем,
        // а причину показываем словами (см. FullscreenCamera).
        if (m_talkActive) {
            m_talkActive = false;
            m_talkError = reason;
            emit talkChanged();
        }
    });
}

QString ApiClient::cameraError(const QString &cameraKey) const
{
    const Connection *c = connectionOfKey(cameraKey);
    if (!c) {
        return QString();
    }
    return c->cameraErrors.value(cameraOfKey(cameraKey));
}

QString ApiClient::streamUrl(const QString &cameraKey, bool subStream) const
{
    if (cameraKey.isEmpty()) {
        return QString();
    }
    const Connection *c = connectionOfKey(cameraKey);
    if (!c) {
        return QString();
    }
    const QString cameraId = cameraOfKey(cameraKey);

    // Если сервер уже назвал адрес — берём его: там учтён номер канала и
    // учётные данные внешнего доступа.
    const QHash<QString, QString> &cache = subStream ? c->subUrls : c->mainUrls;
    const auto cached = cache.constFind(cameraId);
    if (cached != cache.constEnd()) {
        return cached.value();
    }

    if (c->mediaHost.isEmpty()) {
        return QString();
    }

    // Запасной путь — прямое имя потока в медиасервере. Нужен, пока ответ
    // сервера не пришёл, и на старом сервере без /client-stream.
    const QString path = subStream
        ? cameraId + QStringLiteral("_sub")
        : cameraId;

    const QString credentials = c->mediaUser.isEmpty()
        ? QString()
        : QStringLiteral("%1:%2@")
              .arg(QString::fromUtf8(QUrl::toPercentEncoding(c->mediaUser)),
                   QString::fromUtf8(QUrl::toPercentEncoding(c->mediaPassword)));

    return QStringLiteral("rtsp://%1%2:%3/%4")
        .arg(credentials, c->mediaHost)
        .arg(c->mediaPort)
        .arg(path);
}

QString ApiClient::snapshotUrl(const QString &cameraKey) const
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->url.isEmpty()) {
        return QString();
    }

    // Токен в адресе, а не в заголовке: элемент Image в QML не умеет
    // добавлять заголовки к запросу картинки.
    return QStringLiteral("%1/api/v1/cameras/%2/snapshot?jwt=%3")
        .arg(c->url, cameraOfKey(cameraKey), c->token);
}

QString ApiClient::authorizedUrl(const QString &path, const QString &connectionId) const
{
    const Connection *c = connectionId.isEmpty() ? &active() : connection(connectionId);
    if (path.isEmpty() || !c || c->url.isEmpty()) {
        return QString();
    }

    // Сервер принимает токен и как `token`, и как `jwt` — так сложилось
    // исторически у разных потребителей. Здесь используем `jwt`, чтобы
    // не путать его с адресом потока событий.
    return QStringLiteral("%1%2%3jwt=%4")
        .arg(c->url, path,
             path.contains(QLatin1Char('?')) ? QStringLiteral("&") : QStringLiteral("?"),
             c->token);
}

QString ApiClient::liveStreamUrl(const QString &connectionId) const
{
    const Connection *c = connectionId.isEmpty() ? &active() : connection(connectionId);
    if (!c || c->url.isEmpty() || c->token.isEmpty()) {
        return QString();
    }
    return QStringLiteral("%1/api/v1/events/stream?token=%2").arg(c->url, c->token);
}

QString ApiClient::tracksStreamUrl(const QString &cameraKey) const
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->url.isEmpty() || c->token.isEmpty()) {
        return QString();
    }
    return QStringLiteral("%1/api/v1/cameras/%2/tracks?token=%3")
        .arg(c->url, cameraOfKey(cameraKey), c->token);
}

QVariantMap ApiClient::camera(const QString &cameraKey) const
{
    if (cameraKey.isEmpty()) {
        return {};
    }

    const QString key = makeKey(connectionIdOfKey(cameraKey), cameraOfKey(cameraKey));
    for (const QVariant &value : m_cameras) {
        const QVariantMap item = value.toMap();
        if (item.value(QStringLiteral("key")).toString() == key) {
            return item;
        }
    }

    // Ключ мог прийти из раскладки прежней версии, где записан голый
    // идентификатор: тогда ищем по нему среди камер всех серверов.
    if (!cameraKey.contains(QLatin1Char('|'))) {
        for (const QVariant &value : m_cameras) {
            const QVariantMap item = value.toMap();
            if (item.value(QStringLiteral("id")).toString() == cameraKey) {
                return item;
            }
        }
    }
    return {};
}

bool ApiClient::cameraPtz(const QString &cameraId) const
{
    // Признак ставит оператор в карточке камеры: «поворотная». Угадывать
    // по производителю нельзя — в парке есть поворотные камеры разных
    // марок и стационарные того же производителя.
    return camera(cameraId).value(QStringLiteral("ptz")).toBool();
}

QString ApiClient::cameraName(const QString &cameraId) const
{
    const QVariantMap item = camera(cameraId);
    const QString name = item.value(QStringLiteral("name")).toString();
    // Безымянные камеры показываем адресом: пустой заголовок окна
    // оператор не свяжет с конкретным устройством.
    return name.isEmpty() ? item.value(QStringLiteral("ip")).toString() : name;
}

void ApiClient::setPtzBusy(bool value)
{
    if (m_ptzBusy == value) {
        return;
    }
    m_ptzBusy = value;
    emit ptzChanged();
}

void ApiClient::setPtzError(const QString &message)
{
    if (m_ptzError == message) {
        return;
    }
    m_ptzError = message;
    emit ptzChanged();
}

void ApiClient::ptzRequest(const QString &cameraKey, const QString &path, const QByteArray &body)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    setPtzBusy(true);

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + path));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());
    request.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/json"));

    QNetworkReply *reply = m_net.post(request, body);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();
        setPtzBusy(false);

        if (reply->error() != QNetworkReply::NoError) {
            // Сервер отвечает причиной («нет права», «камера не ответила»)
            // и подробностью от самой камеры. Показываем обе: без
            // подробности на стенде трудно понять, что именно отказало.
            const QJsonObject object = QJsonDocument::fromJson(reply->readAll()).object();
            QString message = object.value(QStringLiteral("error")).toString();
            const QString details = object.value(QStringLiteral("details")).toString();
            if (!details.isEmpty()) {
                message += QStringLiteral(": ") + details;
            }
            setPtzError(message.isEmpty() ? reply->errorString() : message);
            return;
        }
        setPtzError(QString());
    });
}

double ApiClient::ptzSpeed(const QString &cameraKey) const
{
    QSettings settings;
    const double value = settings
        .value(QStringLiteral("ptz/speed/") + cameraKey, kPtzSpeedDefault)
        .toDouble();
    return qBound(kPtzSpeedMin, value, 1.0);
}

int ApiClient::ptzStepMs(const QString &cameraKey) const
{
    QSettings settings;
    const int value = settings
        .value(QStringLiteral("ptz/step/") + cameraKey, kPtzStepDefaultMs)
        .toInt();
    return qBound(kPtzStepMinMs, value, kPtzStepMaxMs);
}

void ApiClient::setPtzSpeed(const QString &cameraKey, double speed)
{
    if (cameraKey.isEmpty()) {
        return;
    }
    const double clamped = qBound(kPtzSpeedMin, speed, 1.0);
    QSettings settings;
    settings.setValue(QStringLiteral("ptz/speed/") + cameraKey, clamped);
    emit ptzPaceChanged();
}

void ApiClient::setPtzStepMs(const QString &cameraKey, int stepMs)
{
    if (cameraKey.isEmpty()) {
        return;
    }
    const int clamped = qBound(kPtzStepMinMs, stepMs, kPtzStepMaxMs);
    QSettings settings;
    settings.setValue(QStringLiteral("ptz/step/") + cameraKey, clamped);
    emit ptzPaceChanged();
}

void ApiClient::ptzMove(const QString &cameraKey, double pan, double tilt,
                        double zoom, int durationMs)
{
    // Скорость оператора — доля от максимальной. Множитель живёт здесь,
    // а не в кнопках пульта: так настройка действует на любое движение,
    // а сама камера получает те же pan/tilt/zoom, что и раньше, только
    // меньше по модулю (сервер ограничивает их диапазоном -1..1).
    const double speed = ptzSpeed(cameraKey);
    pan *= speed;
    tilt *= speed;
    zoom *= speed;

    const QJsonObject body{
        {QStringLiteral("pan"), pan},
        {QStringLiteral("tilt"), tilt},
        {QStringLiteral("zoom"), zoom},
        {QStringLiteral("duration_ms"), durationMs},
    };
    qInfo("ПТЗ: шаг pan=%.2f tilt=%.2f zoom=%.2f, %d мс (скорость %d%%)",
          pan, tilt, zoom, durationMs, qRound(speed * 100));
    ptzRequest(cameraKey, QStringLiteral("/ptz/move"),
               QJsonDocument(body).toJson(QJsonDocument::Compact));
}

void ApiClient::ptzStop(const QString &cameraId)
{
    ptzRequest(cameraId, QStringLiteral("/ptz/stop"), QByteArrayLiteral("{}"));
}

void ApiClient::ptzGotoPreset(const QString &cameraId, const QString &token)
{
    const QJsonObject body{{QStringLiteral("token"), token}};
    ptzRequest(cameraId, QStringLiteral("/ptz/presets/goto"),
               QJsonDocument(body).toJson(QJsonDocument::Compact));
}

void ApiClient::refreshPtzPresets(const QString &cameraKey)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/ptz/presets")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        // Отсутствие пресетов — не ошибка: сервер возвращает пустой список
        // и когда их не сохранили, и когда камера их не поддерживает.
        if (reply->error() != QNetworkReply::NoError) {
            m_ptzPresets.clear();
            emit ptzChanged();
            return;
        }

        const QJsonArray list = QJsonDocument::fromJson(reply->readAll()).array();
        m_ptzPresets.clear();
        for (const QJsonValue &value : list) {
            const QJsonObject preset = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("token"), preset.value(QStringLiteral("token")).toString());
            item.insert(QStringLiteral("name"), preset.value(QStringLiteral("name")).toString());
            // Подпись для списка: у камер нашего парка позиции часто без
            // имени, и пустая строка в списке выглядела бы как сбой.
            const QString name = item.value(QStringLiteral("name")).toString();
            item.insert(QStringLiteral("title"),
                        name.isEmpty()
                            ? tr("Позиция %1").arg(item.value(QStringLiteral("token")).toString())
                            : name);
            m_ptzPresets.append(item);
        }
        emit ptzChanged();
    });
}

namespace {

/**
 * Время сервера (RFC3339 с поясом) в миллисекундах эпохи.
 *
 * События приходят с микросекундами («…38.471909+03:00»), а Qt читает
 * доли секунды только до миллисекунд и на лишних знаках возвращает
 * недопустимое время. Отрезаем лишние знаки: точности до миллисекунды
 * оператору всё равно хватает.
 */
qint64 serverTimeMs(const QString &text)
{
    QDateTime parsed = QDateTime::fromString(text, Qt::ISODate);
    if (!parsed.isValid()) {
        static const QRegularExpression micros(QStringLiteral("(\\.\\d{3})\\d+"));
        parsed = QDateTime::fromString(QString(text).replace(micros, QStringLiteral("\\1")),
                                       Qt::ISODate);
    }
    return parsed.isValid() ? parsed.toMSecsSinceEpoch() : 0;
}

/** Время в виде, который понимает сервер: RFC3339 по UTC. */
QString serverTimeText(qint64 ms)
{
    return QDateTime::fromMSecsSinceEpoch(ms).toUTC().toString(Qt::ISODate);
}

} // namespace

void ApiClient::loadArchiveMonth(const QString &cameraKey, int year, int month)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }
    // Записи лежат на том сервере, чья это камера: у двух серверов свои
    // хранилища и свои идентификаторы камер.
    const QString cameraId = cameraOfKey(cameraKey);

    // Границы месяца считаем здесь: интерфейсу для календаря достаточно
    // знать год и месяц, а не возиться с числом дней в феврале.
    const QDate first(year, month, 1);
    const QDate last = first.addMonths(1).addDays(-1);

    QNetworkRequest request(QUrl(c->url
        + QStringLiteral("/api/v1/recordings/calendar?camera_id=")
        + QString::fromLatin1(QUrl::toPercentEncoding(cameraId))
        + QStringLiteral("&from=") + first.toString(Qt::ISODate)
        + QStringLiteral("&to=") + last.toString(Qt::ISODate)));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        if (reply->error() != QNetworkReply::NoError) {
            // Пустой календарь вместо ошибки: у учётной записи без права на
            // архив запрос откажет, и это нормальная ситуация. Причина
            // остаётся в журнале.
            qWarning("Архив: календарь не получен: %s", qPrintable(reply->errorString()));
            m_archiveDays.clear();
            emit archiveDaysChanged();
            return;
        }

        const QJsonArray days = QJsonDocument::fromJson(reply->readAll())
                                    .object()
                                    .value(QStringLiteral("days"))
                                    .toArray();
        m_archiveDays.clear();
        for (const QJsonValue &value : days) {
            const QJsonObject day = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("date"), day.value(QStringLiteral("date")).toString());
            // Записей и событий может не быть вовсе — тогда сутки в
            // календаре просто не помечаются как доступные.
            item.insert(QStringLiteral("count"), day.value(QStringLiteral("count")).toInt());
            item.insert(QStringLiteral("duration"),
                        day.value(QStringLiteral("duration")).toDouble());
            item.insert(QStringLiteral("events"), day.value(QStringLiteral("events")).toInt());
            m_archiveDays.append(item);
        }
        emit archiveDaysChanged();
    });
}

void ApiClient::loadArchiveDay(const QString &cameraKey, const QString &date)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || date.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }
    const QString cameraId = cameraOfKey(cameraKey);

    if (!m_archiveBusy) {
        m_archiveBusy = true;
        emit archiveBusyChanged();
    }

    QNetworkRequest request(QUrl(c->url
        + QStringLiteral("/api/v1/recordings/timeline?camera_id=")
        + QString::fromLatin1(QUrl::toPercentEncoding(cameraId))
        + QStringLiteral("&date=") + QString::fromLatin1(QUrl::toPercentEncoding(date))));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        m_archiveBusy = false;
        emit archiveBusyChanged();

        if (reply->error() != QNetworkReply::NoError) {
            // Причину берём из тела, если сервер её назвал: «нет права» и
            // «сеть недоступна» лечатся по-разному.
            const QJsonDocument failed = QJsonDocument::fromJson(reply->readAll());
            const QString serverError = failed.object().value(QStringLiteral("error")).toString();
            m_archiveError = serverError.isEmpty() ? reply->errorString() : serverError;
            m_archiveItems.clear();
            m_archiveMarks.clear();
            emit archiveDayChanged();
            return;
        }

        const QJsonObject doc = QJsonDocument::fromJson(reply->readAll()).object();

        m_archiveError.clear();
        // Начало и конец суток нужны для подписей шкалы: доли без них
        // ничего не говорят оператору.
        m_archiveDayStartMs = static_cast<qint64>(doc.value(QStringLiteral("day_start_ms")).toDouble());
        m_archiveDayEndMs = static_cast<qint64>(doc.value(QStringLiteral("day_end_ms")).toDouble());
        m_archiveTzOffsetSec = doc.value(QStringLiteral("tz_offset_sec")).toInt();

        m_archiveItems.clear();
        const QJsonArray items = doc.value(QStringLiteral("items")).toArray();
        for (const QJsonValue &value : items) {
            const QJsonObject record = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("id"), record.value(QStringLiteral("id")).toString());
            item.insert(QStringLiteral("startMs"),
                        serverTimeMs(record.value(QStringLiteral("start_time")).toString()));
            item.insert(QStringLiteral("endMs"),
                        serverTimeMs(record.value(QStringLiteral("end_time")).toString()));
            // Доли от полуночи уже посчитаны сервером — по ним шкала
            // рисует полосу без пересчёта времени.
            item.insert(QStringLiteral("startRatio"),
                        record.value(QStringLiteral("start_ratio")).toDouble());
            item.insert(QStringLiteral("endRatio"),
                        record.value(QStringLiteral("end_ratio")).toDouble());
            // Путь в хранилище: по нему плеер строит адрес файла.
            item.insert(QStringLiteral("path"), record.value(QStringLiteral("file_path")).toString());
            item.insert(QStringLiteral("trigger"),
                        record.value(QStringLiteral("trigger_type")).toString());
            item.insert(QStringLiteral("detail"),
                        record.value(QStringLiteral("trigger_detail")).toString());
            item.insert(QStringLiteral("protected"),
                        record.value(QStringLiteral("protected")).toBool(false));
            m_archiveItems.append(item);
        }

        m_archiveMarks.clear();
        const QJsonArray detections = doc.value(QStringLiteral("detections")).toArray();
        for (const QJsonValue &value : detections) {
            const QJsonObject mark = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("class"), mark.value(QStringLiteral("class")).toString());
            item.insert(QStringLiteral("kind"), mark.value(QStringLiteral("kind")).toString());
            item.insert(QStringLiteral("count"), mark.value(QStringLiteral("count")).toInt());
            item.insert(QStringLiteral("startRatio"),
                        mark.value(QStringLiteral("start_ratio")).toDouble());
            item.insert(QStringLiteral("endRatio"),
                        mark.value(QStringLiteral("end_ratio")).toDouble());
            m_archiveMarks.append(item);
        }

        emit archiveDayChanged();
    });
}

QString ApiClient::archiveFileUrl(const QString &cameraKey, const QString &filePath) const
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || filePath.isEmpty() || !c || c->url.isEmpty() || c->token.isEmpty()) {
        return QString();
    }

    // Путь кодируем целиком: в нём есть слэши и двоеточие схемы хранилища
    // («minio:recordings/...»), и без кодирования сервер не разобрал бы
    // параметр.
    return QStringLiteral("%1/api/v1/recordings/file?path=%2&jwt=%3")
        .arg(c->url,
             QString::fromLatin1(QUrl::toPercentEncoding(filePath)),
             c->token);
}

void ApiClient::searchArchive(const QString &query, const QString &fromDate,
                              const QString &toDate)
{
    if (query.trimmed().isEmpty() || active().token.isEmpty() || active().url.isEmpty()) {
        return;
    }

    if (!m_archiveSearchBusy) {
        m_archiveSearchBusy = true;
        emit archiveSearchBusyChanged();
    }

    // Период передаём датами включительно: сервер сам разворачивает их
    // в границы суток по своему поясу, и оператору не надо думать о том,
    // в каком поясе живёт камера.
    QString url = active().url + QStringLiteral("/api/v1/archive/search?q=")
            + QString::fromLatin1(QUrl::toPercentEncoding(query.trimmed()));
    if (!fromDate.isEmpty()) {
        url += QStringLiteral("&from_date=") + fromDate;
    }
    if (!toDate.isEmpty()) {
        url += QStringLiteral("&to_date=") + toDate;
    }
    // Больше полусотни строк оператор всё равно не просматривает, а каждая
    // находка — это событие с подписью; остальное доступно сужением периода.
    url += QStringLiteral("&limit=50");

    QNetworkRequest request{QUrl(url)};
    request.setRawHeader("Authorization", "Bearer " + active().token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        m_archiveSearchBusy = false;
        emit archiveSearchBusyChanged();

        if (reply->error() != QNetworkReply::NoError) {
            const QJsonDocument failed = QJsonDocument::fromJson(reply->readAll());
            const QString serverError = failed.object().value(QStringLiteral("error")).toString();
            m_archiveSearchError = serverError.isEmpty() ? reply->errorString() : serverError;
            m_archiveSearchResults.clear();
            m_archiveSearchTotal = 0;
            emit archiveSearchChanged();
            return;
        }

        const QJsonObject doc = QJsonDocument::fromJson(reply->readAll()).object();

        m_archiveSearchError.clear();
        m_archiveSearchTotal = doc.value(QStringLiteral("total")).toInt();
        m_archiveSearchResults.clear();

        const QJsonArray results = doc.value(QStringLiteral("results")).toArray();
        for (const QJsonValue &value : results) {
            const QJsonObject hit = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("eventId"),
                        hit.value(QStringLiteral("event_id")).toString());
            item.insert(QStringLiteral("cameraId"),
                        hit.value(QStringLiteral("camera_id")).toString());
            // Ключ камеры для перехода: поиск идёт по активному серверу,
            // а камера в находке — его же.
            item.insert(QStringLiteral("cameraKey"),
                        makeKey(m_activeId, hit.value(QStringLiteral("camera_id")).toString()));
            item.insert(QStringLiteral("cameraName"),
                        hit.value(QStringLiteral("camera_name")).toString());
            item.insert(QStringLiteral("timeMs"),
                        serverTimeMs(hit.value(QStringLiteral("timestamp")).toString()));
            item.insert(QStringLiteral("objectClass"),
                        hit.value(QStringLiteral("object_class")).toString());
            // Номер и подпись — то, по чему оператор и выбирает строку.
            item.insert(QStringLiteral("plateText"),
                        hit.value(QStringLiteral("plate_text")).toString());
            item.insert(QStringLiteral("plateMatch"),
                        hit.value(QStringLiteral("plate_match")).toString());
            item.insert(QStringLiteral("caption"),
                        hit.value(QStringLiteral("caption")).toString());
            item.insert(QStringLiteral("matchedName"),
                        hit.value(QStringLiteral("matched_name")).toString());
            // Признак «нашлось только по описанию кадра»: подпись может
            // ошибиться, и оператор должен это видеть.
            item.insert(QStringLiteral("byCaption"),
                        hit.value(QStringLiteral("by_caption")).toBool(false));
            m_archiveSearchResults.append(item);
        }

        emit archiveSearchChanged();
    });
}

void ApiClient::loadArchiveEvents(const QString &cameraKey, qint64 fromMs, qint64 toMs)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || fromMs <= 0 || toMs <= fromMs || !c || c->token.isEmpty()
            || c->url.isEmpty()) {
        return;
    }
    const QString cameraId = cameraOfKey(cameraKey);

    // Время — по UTC: границы суток уже посчитаны сервером и пришли
    // вместе со шкалой, поэтому пояс тут ни при чём.
    const QString url = c->url
            + QStringLiteral("/api/v1/events?camera_id=")
            + QString::fromLatin1(QUrl::toPercentEncoding(cameraId))
            + QStringLiteral("&from=")
            + QString::fromLatin1(QUrl::toPercentEncoding(serverTimeText(fromMs)))
            + QStringLiteral("&to=")
            + QString::fromLatin1(QUrl::toPercentEncoding(serverTimeText(toMs)))
            + QStringLiteral("&page_size=100");

    QNetworkRequest request{QUrl(url)};
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        if (reply->error() != QNetworkReply::NoError) {
            // Список событий — подсказка, а не основа окна: без него архив
            // работает, поэтому причину пишем в журнал, а не на экран.
            qWarning("Архив: список событий суток не получен: %s",
                     qPrintable(reply->errorString()));
            m_archiveDayEvents.clear();
            emit archiveDayEventsChanged();
            return;
        }

        const QJsonArray events = QJsonDocument::fromJson(reply->readAll())
                                      .object()
                                      .value(QStringLiteral("events"))
                                      .toArray();
        m_archiveDayEvents.clear();
        for (const QJsonValue &value : events) {
            const QJsonObject event = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("id"), event.value(QStringLiteral("id")).toString());
            item.insert(QStringLiteral("timeMs"),
                        serverTimeMs(event.value(QStringLiteral("timestamp")).toString()));
            item.insert(QStringLiteral("objectClass"),
                        event.value(QStringLiteral("object_class")).toString());
            item.insert(QStringLiteral("kind"),
                        event.value(QStringLiteral("event_kind")).toString());
            // Номер лежит в метаданных события: отдельного поля у списка нет.
            const QJsonObject metadata = event.value(QStringLiteral("metadata")).toObject();
            item.insert(QStringLiteral("plateText"),
                        metadata.value(QStringLiteral("plate_text")).toString());
            item.insert(QStringLiteral("caption"),
                        event.value(QStringLiteral("caption")).toString());
            item.insert(QStringLiteral("matchedName"),
                        event.value(QStringLiteral("matched_name")).toString());
            m_archiveDayEvents.append(item);
        }

        emit archiveDayEventsChanged();
    });
}

void ApiClient::patchCamera(const QString &cameraKey, const QString &path,
                            const QJsonObject &body,
                            const std::function<void(const QJsonDocument &)> &done,
                            const std::function<void(const QString &)> &failed)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + path));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());
    request.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/json"));

    // PATCH: готового метода в QNetworkAccessManager нет, поэтому запрос
    // собирается вручную. Сервер отвечает изменённым документом — его и
    // показываем, а не то, что отправили: он мог поправить поля.
    QNetworkReply *reply = m_net.sendCustomRequest(
        request, QByteArrayLiteral("PATCH"),
        QJsonDocument(body).toJson(QJsonDocument::Compact));

    connect(reply, &QNetworkReply::finished, this, [reply, done, failed]() {
        reply->deleteLater();
        const QByteArray payload = reply->readAll();

        if (reply->error() != QNetworkReply::NoError) {
            const QJsonDocument doc = QJsonDocument::fromJson(payload);
            QString message = doc.object().value(QStringLiteral("error")).toString();
            const QString details = doc.object().value(QStringLiteral("details")).toString();
            if (!details.isEmpty()) {
                message += QStringLiteral(": ") + details;
            }
            if (message.isEmpty()) {
                message = reply->errorString();
            }
            failed(message);
            return;
        }
        done(QJsonDocument::fromJson(payload));
    });
}

void ApiClient::loadDetection(const QString &cameraKey)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    if (!m_detectionBusy) {
        m_detectionBusy = true;
        emit detectionBusyChanged();
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/detection")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        m_detectionBusy = false;
        emit detectionBusyChanged();

        if (reply->error() != QNetworkReply::NoError) {
            const QJsonObject object = QJsonDocument::fromJson(reply->readAll()).object();
            const QString message = object.value(QStringLiteral("error")).toString();
            m_detectionError = message.isEmpty() ? reply->errorString() : message;
            m_detectionSettings.clear();
            emit detectionChanged();
            return;
        }

        m_detectionError.clear();
        m_detectionSettings = QJsonDocument::fromJson(reply->readAll()).object().toVariantMap();
        emit detectionChanged();
    });
}

void ApiClient::saveDetection(const QString &cameraKey, const QVariantMap &settings)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QJsonObject body = QJsonObject::fromVariantMap(settings);
    // Служебные поля чтения серверу не нужны: камеру и метку времени он
    // выставляет сам.
    body.remove(QStringLiteral("camera_id"));
    body.remove(QStringLiteral("updated_at"));

    if (!m_detectionBusy) {
        m_detectionBusy = true;
        emit detectionBusyChanged();
    }

    patchCamera(cameraKey, QStringLiteral("/detection"), body,
                [this](const QJsonDocument &doc) {
                    m_detectionBusy = false;
                    emit detectionBusyChanged();
                    m_detectionError.clear();
                    m_detectionSettings = doc.object().toVariantMap();
                    emit detectionChanged();
                },
                [this](const QString &message) {
                    m_detectionBusy = false;
                    emit detectionBusyChanged();
                    m_detectionError = message;
                    emit detectionChanged();
                });
}

void ApiClient::loadPtzAuto(const QString &cameraKey)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/ptz/auto")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        if (reply->error() != QNetworkReply::NoError) {
            // Авто-возврат — необязательная возможность: у камеры без PTZ
            // её просто нет, и это не ошибка настройки аналитики.
            m_ptzAutoSettings.clear();
            m_ptzSettingsError.clear();
            emit ptzSettingsChanged();
            return;
        }

        const QJsonObject state = QJsonDocument::fromJson(reply->readAll()).object();
        // Настройки лежат вложенными: снаружи ещё состояние (дома ли камера).
        QVariantMap settings = state.value(QStringLiteral("settings")).toObject().toVariantMap();
        settings.insert(QStringLiteral("at_home"),
                        state.value(QStringLiteral("at_home")).toBool());
        m_ptzAutoSettings = settings;
        emit ptzSettingsChanged();
    });
}

void ApiClient::savePtzAuto(const QString &cameraKey, const QVariantMap &settings)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QJsonObject body = QJsonObject::fromVariantMap(settings);
    // Поля состояния и координаты дома сервер считает сам: отправлять их
    // обратно значило бы утверждать, что камера стоит там же, где стояла.
    for (const char *field : {"at_home", "has_home", "home_pan", "home_tilt", "home_zoom"}) {
        body.remove(QString::fromLatin1(field));
    }

    patchCamera(cameraKey, QStringLiteral("/ptz/auto"), body,
                [this](const QJsonDocument &doc) {
                    m_ptzSettingsError.clear();
                    QVariantMap saved = doc.object().toVariantMap();
                    // Ответ — сами настройки, без обёртки состояния.
                    m_ptzAutoSettings = saved;
                    emit ptzSettingsChanged();
                },
                [this](const QString &message) {
                    m_ptzSettingsError = message;
                    emit ptzSettingsChanged();
                });
}

void ApiClient::loadPtzTrack(const QString &cameraKey)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/cameras/")
                                + cameraId + QStringLiteral("/ptz/track")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        if (reply->error() != QNetworkReply::NoError) {
            m_ptzTrackSettings.clear();
            m_ptzSettingsError.clear();
            emit ptzSettingsChanged();
            return;
        }

        const QJsonObject state = QJsonDocument::fromJson(reply->readAll()).object();
        QVariantMap settings = state.value(QStringLiteral("settings")).toObject().toVariantMap();
        // Режим (idle, tracking, searching…) — то, по чему видно, что
        // слежение работает; он тоже нужен окну настроек.
        settings.insert(QStringLiteral("mode"), state.value(QStringLiteral("mode")).toString());
        m_ptzTrackSettings = settings;
        emit ptzSettingsChanged();
    });
}

void ApiClient::savePtzTrack(const QString &cameraKey, const QVariantMap &settings)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QJsonObject body = QJsonObject::fromVariantMap(settings);
    for (const char *field : {"mode", "track_id", "candidate_frames", "last_seen"}) {
        body.remove(QString::fromLatin1(field));
    }

    patchCamera(cameraKey, QStringLiteral("/ptz/track"), body,
                [this](const QJsonDocument &doc) {
                    m_ptzSettingsError.clear();
                    m_ptzTrackSettings = doc.object().toVariantMap();
                    emit ptzSettingsChanged();
                },
                [this](const QString &message) {
                    m_ptzSettingsError = message;
                    emit ptzSettingsChanged();
                });
}

void ApiClient::loadArchiveBookmarks(const QString &cameraKey, qint64 fromMs, qint64 toMs)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || fromMs <= 0 || toMs <= fromMs || !c || c->token.isEmpty()
            || c->url.isEmpty()) {
        return;
    }
    const QString cameraId = cameraOfKey(cameraKey);

    const QString url = c->url
            + QStringLiteral("/api/v1/archive/bookmarks?camera_id=")
            + QString::fromLatin1(QUrl::toPercentEncoding(cameraId))
            + QStringLiteral("&from=")
            + QString::fromLatin1(QUrl::toPercentEncoding(serverTimeText(fromMs)))
            + QStringLiteral("&to=")
            + QString::fromLatin1(QUrl::toPercentEncoding(serverTimeText(toMs)));

    QNetworkRequest request{QUrl(url)};
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply]() {
        reply->deleteLater();

        if (reply->error() != QNetworkReply::NoError) {
            // Закладки — подсказка на шкале, а не основа архива: без них
            // окно работает, поэтому причину пишем в журнал.
            qWarning("Архив: закладки не получены: %s", qPrintable(reply->errorString()));
            m_archiveBookmarks.clear();
            emit archiveBookmarksChanged();
            return;
        }

        const QJsonArray list = QJsonDocument::fromJson(reply->readAll())
                                    .object().value(QStringLiteral("bookmarks")).toArray();
        m_archiveBookmarks.clear();
        for (const QJsonValue &value : list) {
            const QJsonObject bookmark = value.toObject();
            QVariantMap item;
            item.insert(QStringLiteral("id"), bookmark.value(QStringLiteral("id")).toString());
            item.insert(QStringLiteral("timeMs"),
                        serverTimeMs(bookmark.value(QStringLiteral("timestamp")).toString()));
            item.insert(QStringLiteral("comment"),
                        bookmark.value(QStringLiteral("comment")).toString());
            item.insert(QStringLiteral("author"),
                        bookmark.value(QStringLiteral("author")).toString());
            m_archiveBookmarks.append(item);
        }
        emit archiveBookmarksChanged();
    });
}

void ApiClient::addArchiveBookmark(const QString &cameraKey, qint64 absMs, const QString &comment)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || absMs <= 0 || !c || c->token.isEmpty() || c->url.isEmpty()) {
        return;
    }

    QNetworkRequest request(QUrl(c->url + QStringLiteral("/api/v1/archive/bookmarks")));
    request.setRawHeader("Authorization", "Bearer " + c->token.toUtf8());
    request.setHeader(QNetworkRequest::ContentTypeHeader, QStringLiteral("application/json"));

    QJsonObject body;
    body.insert(QStringLiteral("camera_id"), cameraOfKey(cameraKey));
    // Момент — строкой RFC3339 с миллисекундами: кадр это 1/25 секунды,
    // и округление до целой секунды вернуло бы оператора не к тому кадру.
    body.insert(QStringLiteral("timestamp"), serverTimeText(absMs));
    body.insert(QStringLiteral("comment"), comment.trimmed());

    QNetworkReply *reply = m_net.post(request, QJsonDocument(body).toJson(QJsonDocument::Compact));
    connect(reply, &QNetworkReply::finished, this, [this, reply, cameraKey]() {
        reply->deleteLater();

        if (reply->error() != QNetworkReply::NoError) {
            const QJsonObject object = QJsonDocument::fromJson(reply->readAll()).object();
            const QString message = object.value(QStringLiteral("error")).toString();
            qWarning("Архив: закладка не сохранена: %s",
                     qPrintable(message.isEmpty() ? reply->errorString() : message));
            return;
        }

        const QJsonObject bookmark = QJsonDocument::fromJson(reply->readAll()).object();
        QVariantMap item;
        item.insert(QStringLiteral("id"), bookmark.value(QStringLiteral("id")).toString());
        item.insert(QStringLiteral("timeMs"),
                    serverTimeMs(bookmark.value(QStringLiteral("timestamp")).toString()));
        item.insert(QStringLiteral("comment"),
                    bookmark.value(QStringLiteral("comment")).toString());
        item.insert(QStringLiteral("author"),
                    bookmark.value(QStringLiteral("author")).toString());

        // Дописываем в список сами: перезапрос всех закладок суток ради
        // одной метки гонял бы лишний запрос.
        m_archiveBookmarks.append(item);
        emit archiveBookmarksChanged();
    });
}

void ApiClient::removeArchiveBookmark(const QString &id)
{
    if (id.isEmpty() || !active().authenticated()) {
        return;
    }

    // Закладка могла быть с любого подключения: ищем, где она есть.
    for (const Connection &c : m_connections) {
        if (!c.authenticated() || c.url.isEmpty()) {
            continue;
        }
        QNetworkRequest request(QUrl(c.url + QStringLiteral("/api/v1/archive/bookmarks/") + id));
        request.setRawHeader("Authorization", "Bearer " + c.token.toUtf8());

        QNetworkReply *reply = m_net.deleteResource(request);
        connect(reply, &QNetworkReply::finished, this, [this, reply, id]() {
            reply->deleteLater();
            if (reply->error() != QNetworkReply::NoError) {
                // 404 — закладки уже нет (убрали на другом месте): это не
                // ошибка, просто убираем её из списка.
                const int status = reply->attribute(QNetworkRequest::HttpStatusCodeAttribute).toInt();
                if (status != 404) {
                    qWarning("Архив: закладка не удалена: %s",
                             qPrintable(reply->errorString()));
                    return;
                }
            }
            for (int i = 0; i < m_archiveBookmarks.size(); ++i) {
                if (m_archiveBookmarks.at(i).toMap().value(QStringLiteral("id")).toString() == id) {
                    m_archiveBookmarks.removeAt(i);
                    break;
                }
            }
            emit archiveBookmarksChanged();
        });
    }
}

void ApiClient::downloadClip(const QString &cameraKey, const QString &filePath,
                             double fromSec, double toSec,
                             const QString &directory, const QString &name)
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || filePath.isEmpty() || !c || c->token.isEmpty()
            || c->url.isEmpty()) {
        return;
    }

    m_clipError.clear();
    m_clipPath.clear();
    m_clipBusy = true;
    emit clipChanged();

    // Токен — параметром: маршрут вырезки живёт там же, где отдача файла
    // записи, и читает токен из строки запроса.
    const QString url = c->url
            + QStringLiteral("/api/v1/recordings/clip?path=")
            + QString::fromLatin1(QUrl::toPercentEncoding(filePath))
            + QStringLiteral("&from=") + QString::number(fromSec, 'f', 3)
            + QStringLiteral("&to=") + QString::number(toSec, 'f', 3)
            + QStringLiteral("&jwt=") + c->token;

    QNetworkRequest request{QUrl(url)};
    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this, [this, reply, directory, name]() {
        reply->deleteLater();

        m_clipBusy = false;

        if (reply->error() != QNetworkReply::NoError) {
            const QJsonDocument doc = QJsonDocument::fromJson(reply->readAll());
            QString message = doc.object().value(QStringLiteral("error")).toString();
            if (message.isEmpty()) {
                message = reply->errorString();
            }
            m_clipError = message;
            emit clipChanged();
            return;
        }

        // Имя файла — то, что предложил оператор; без него — по времени.
        QString fileName = name.trimmed();
        if (fileName.isEmpty()) {
            fileName = QStringLiteral("clip");
        }
        if (!fileName.endsWith(QStringLiteral(".mp4"), Qt::CaseInsensitive)) {
            fileName += QStringLiteral(".mp4");
        }
        const QString path = directory + QLatin1Char('/') + fileName;

        QSaveFile file(path);
        if (!file.open(QIODevice::WriteOnly)) {
            m_clipError = tr("Не удалось создать файл %1").arg(path);
            emit clipChanged();
            return;
        }
        file.write(reply->readAll());
        if (!file.commit()) {
            m_clipError = tr("Не удалось записать файл %1").arg(path);
            emit clipChanged();
            return;
        }

        m_clipPath = path;
        emit clipChanged();
    });
}

QString ApiClient::archiveFrameUrl(const QString &cameraKey, const QString &filePath,
                                  double seconds) const
{
    const Connection *c = connectionOfKey(cameraKey);
    if (cameraKey.isEmpty() || filePath.isEmpty() || !c || c->url.isEmpty() || c->token.isEmpty()) {
        return QString();
    }

    return QStringLiteral("%1/api/v1/recordings/frame?path=%2&t=%3&jwt=%4")
        .arg(c->url,
             QString::fromLatin1(QUrl::toPercentEncoding(filePath)),
             QString::number(seconds, 'f', 2),
             c->token);
}

void ApiClient::loadCameraReport(const QString &cameraKey, int hours)
{
    const Connection *c = connectionOfKey(cameraKey);
    const QString cameraId = cameraOfKey(cameraKey);
    if (cameraKey.isEmpty() || cameraId.isEmpty() || !c || c->url.isEmpty()
        || c->token.isEmpty()) {
        return;
    }

    // Период проверяем здесь, а не доверяем окну: сервер ограничивает
    // срок сам, но и запрос на бессмысленный период гонять незачем.
    if (hours < 1) {
        hours = 24;
    }

    // Поколение растёт с каждым запросом: ответы прошлого периода,
    // пришедшие после переключения, уже никому не нужны.
    const quint64 generation = ++m_reportGeneration;
    m_reportCrossings.clear();
    m_reportVisitors.clear();
    m_reportHeatmap.clear();
    m_reportError.clear();
    m_reportPending = 3;
    if (!m_reportBusy) {
        m_reportBusy = true;
        emit reportBusyChanged();
    }
    emit reportChanged();

    const QString base = c->url + QStringLiteral("/api/v1");
    const QString hoursText = QString::number(hours);

    // Посетители считаются по суткам, а за неделю и месяц — по дням:
    // часовых точек за месяц семьсот, и в сводке они не читаются.
    const QString group = hours > 48 ? QStringLiteral("day") : QStringLiteral("hour");

    requestReport(base + QStringLiteral("/cameras/") + cameraId
                      + QStringLiteral("/crossings?hours=") + hoursText,
                  c->token, generation, QStringLiteral("crossings"));
    requestReport(base + QStringLiteral("/visitors?camera_id=") + cameraId
                      + QStringLiteral("&hours=") + hoursText
                      + QStringLiteral("&group=") + group,
                  c->token, generation, QStringLiteral("visitors"));
    requestReport(base + QStringLiteral("/heatmap?camera_id=") + cameraId
                      + QStringLiteral("&hours=") + hoursText,
                  c->token, generation, QStringLiteral("heatmap"));
}

void ApiClient::requestReport(const QString &url, const QString &token,
                              quint64 generation, const QString &field)
{
    QNetworkRequest request{QUrl(url)};
    request.setRawHeader("Authorization", "Bearer " + token.toUtf8());

    QNetworkReply *reply = m_net.get(request);
    connect(reply, &QNetworkReply::finished, this,
            [this, reply, generation, field]() {
                reply->deleteLater();

                // Ответ от прежнего периода — выбрасываем целиком, даже
                // счётчик занятости не трогаем: им уже управляет новый
                // запрос.
                if (generation != m_reportGeneration) {
                    return;
                }

                if (reply->error() != QNetworkReply::NoError) {
                    const QJsonObject object = QJsonDocument::fromJson(reply->readAll()).object();
                    const QString message = object.value(QStringLiteral("error")).toString();
                    if (m_reportError.isEmpty()) {
                        m_reportError = message.isEmpty() ? reply->errorString() : message;
                    }
                } else {
                    const QVariantMap map = QJsonDocument::fromJson(reply->readAll()).object().toVariantMap();
                    if (field == QStringLiteral("crossings")) {
                        m_reportCrossings = map;
                    } else if (field == QStringLiteral("visitors")) {
                        m_reportVisitors = map;
                    } else {
                        m_reportHeatmap = map;
                    }
                }

                if (m_reportPending > 0) {
                    --m_reportPending;
                }
                if (m_reportPending == 0 && m_reportBusy) {
                    m_reportBusy = false;
                    emit reportBusyChanged();
                }
                emit reportChanged();
            });
}
