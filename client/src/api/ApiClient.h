#pragma once

#include <QObject>
#include <QString>
#include <QStringList>
#include <QVariantList>
#include <QHash>
#include <QNetworkAccessManager>

#include <functional>

class QNetworkReply;

/**
 * Связь с серверами NVR.
 *
 * Клиент работает с несколькими серверами сразу: у каждого свой адрес,
 * своя учётная запись и свой токен. Это нужно дежурному, у которого камеры
 * двух объектов должны стоять на одной стене.
 *
 * Камера адресуется ключом «<подключение>|<камера>», а не голым
 * идентификатором: у серверов, развёрнутых из одного шаблона, номера камер
 * совпадают, и голый идентификатор указывал бы на чужую камеру. Раскладки,
 * сохранённые прежней версией (там голый идентификатор), продолжают
 * работать: он относится к активному подключению.
 *
 * «Активное» подключение — то, чьи настройки, планы и поиск сейчас на
 * экране; оператор переключает его в списке серверов.
 *
 * Права проверяет сервер: клиент лишь прячет недоступное, чтобы оператор
 * не нажимал кнопки впустую.
 */
class ApiClient : public QObject
{
    Q_OBJECT

    /** Идёт запрос — интерфейс на это время блокирует кнопки. */
    Q_PROPERTY(bool busy READ busy NOTIFY busyChanged)
    /** Есть вход хотя бы на один сервер: показываем стену, а не вход. */
    Q_PROPERTY(bool authenticated READ authenticated NOTIFY authenticatedChanged)
    Q_PROPERTY(QString userName READ userName NOTIFY userChanged)
    /** Логин активного подключения, сохранённый на этом рабочем месте. */
    Q_PROPERTY(QString savedLogin READ savedLogin NOTIFY userChanged)
    /** Камеры всех подключений: с ключами и именем своего сервера. */
    Q_PROPERTY(QVariantList cameras READ cameras NOTIFY camerasChanged)
    /** Последнее сообщение об ошибке — показывается в окне входа. */
    Q_PROPERTY(QString lastError READ lastError NOTIFY lastErrorChanged)
    /** Адрес активного сервера. */
    Q_PROPERTY(QString serverUrl READ serverUrl NOTIFY serverChanged)

    /**
     * Сохранённые подключения: { id, name, url, user, authenticated, cameras }.
     *
     * Пароль наружу не отдаётся: интерфейсу он не нужен, а показывать его
     * в списке серверов было бы лишним.
     */
    Q_PROPERTY(QVariantList connections READ connections NOTIFY connectionsChanged)
    /** Активное подключение: чьи планы, поиск и настройки на экране. */
    Q_PROPERTY(QString activeConnection READ activeConnection NOTIFY connectionsChanged)

    /**
     * Планы помещений: схемы этажей с расстановкой устройств.
     *
     * Список без расстановки: он нужен для выбора плана; точки тянутся
     * отдельно и только для открытого этажа, иначе клиент при запуске
     * забирал бы расстановку всех этажей сразу.
     */
    Q_PROPERTY(QVariantList plans READ plans NOTIFY plansChanged)
    /** Открытый план: пустой идентификатор — план ещё не выбран. */
    Q_PROPERTY(QString currentPlanId READ currentPlanId NOTIFY planChanged)
    Q_PROPERTY(QString currentPlanName READ currentPlanName NOTIFY planChanged)
    /**
     * Есть ли у плана подложка.
     *
     * План можно завести до того, как появится снимок этажа; тогда
     * клиент показывает подсказку вместо пустого серого прямоугольника.
     */
    Q_PROPERTY(bool planHasImage READ planHasImage NOTIFY planChanged)
    /** Точки открытого плана вместе с состоянием устройств. */
    Q_PROPERTY(QVariantList planPoints READ planPoints NOTIFY planChanged)
    /** Идёт загрузка плана — интерфейс показывает «Загрузка…». */
    Q_PROPERTY(bool planBusy READ planBusy NOTIFY planBusyChanged)
    /**
     * Причина, по которой план не открылся: «нет права», «сеть».
     *
     * Отдельно от lastError: тот показывается в окне входа, и класть
     * туда сетевую ошибку плана значило бы выглядеть как сбой входа.
     */
    Q_PROPERTY(QString planError READ planError NOTIFY planChanged)
    /**
     * Счётчик изменений адресов потоков.
     *
     * Адрес потока становится известен только после ответа сервера, а
     * ячейки строят его в момент привязки камеры. Счётчик нужен, чтобы
     * QML пересчитал адрес, когда ответ придёт.
     */
    Q_PROPERTY(int streamsRevision READ streamsRevision NOTIFY streamsChanged)

public:
    explicit ApiClient(QObject *parent = nullptr);

    bool busy() const { return m_busy; }
    bool authenticated() const;
    QString userName() const;
    QString savedLogin() const;
    QVariantList cameras() const { return m_cameras; }
    QString lastError() const { return m_lastError; }
    QString serverUrl() const;

    QVariantList connections() const;
    QString activeConnection() const { return m_activeId; }

    QVariantList plans() const { return m_plans; }
    QString currentPlanId() const { return m_currentPlanId; }
    QString currentPlanName() const { return m_currentPlanName; }
    bool planHasImage() const { return m_planHasImage; }
    QVariantList planPoints() const { return m_planPoints; }
    bool planBusy() const { return m_planBusy; }
    QString planError() const { return m_planError; }

    /**
     * Вход: адрес сервера можно вводить с портом или без него.
     *
     * Если такой сервер уже есть в списке подключений, вход идёт в него,
     * иначе подключение добавляется. Так «войти на второй сервер» не
     * требует отдельной формы.
     */
    Q_INVOKABLE void login(const QString &server, const QString &user, const QString &password);

    /**
     * Добавляет сервер в список и входит на него, не трогая остальные.
     *
     * Нужно, когда один сервер уже работает: выход из всех подключений
     * ради второго закрыл бы стену.
     */
    Q_INVOKABLE void addConnection(const QString &name, const QString &server,
                                   const QString &user, const QString &password);
    /** Делает подключение активным (его планы, поиск, настройки). */
    Q_INVOKABLE void activateConnection(const QString &id);
    /**
     * Подключения, по которым есть вход: для каждого открывается свой
     * поток событий (см. LiveEvents).
     */
    Q_INVOKABLE QStringList authenticatedConnections() const;
    /** Убирает подключение из списка: его камеры пропадают со стены. */
    Q_INVOKABLE void removeConnection(const QString &id);
    /** Выход из активного подключения; остальные продолжают работать. */
    Q_INVOKABLE void logout();
    Q_INVOKABLE void refreshCameras();

    /**
     * Есть ли право у учётной записи.
     *
     * Пустой список прав — администратор. Если передан ключ камеры,
     * право проверяется у того сервера, которому она принадлежит:
     * на двух серверах права у одного человека разные.
     */
    Q_INVOKABLE bool can(const QString &permission, const QString &cameraKey = QString()) const;

    /**
     * Адрес потока для проигрывания.
     *
     * Строится от адреса медиасервера (порт RTSP-прокси), а не берётся из
     * API: эндпоинт информации о потоке отдаёт либо внутренний адрес
     * go2rtc (`localhost`), либо адрес самой камеры — оба не годятся для
     * клиента на другом рабочем месте.
     *
     * Учётные данные внешнего RTSP подставляет сам клиент: прокси на 9784
     * спрашивает пароль у всех, кто пришёл не с localhost.
     */
    Q_INVOKABLE QString streamUrl(const QString &cameraKey, bool subStream) const;

    /** Снимок кадра: показывается в ячейке, пока нет потока. */
    Q_INVOKABLE QString snapshotUrl(const QString &cameraKey) const;

    /**
     * Токен доступа активного подключения.
     *
     * Нужен там, где запрос делает не код с заголовками, а готовый адрес.
     */
    Q_INVOKABLE QString accessToken() const;

    /**
     * Дополняет путь к API токеном в строке запроса.
     *
     * Путь приходит от сервера в событии (`snapshot_url`) и уже начинается
     * с «/api/v1», поэтому адрес склеивается из адреса сервера и пути.
     * Второй параметр — подключение, от которого пришло событие: у двух
     * серверов разные и адреса, и токены.
     */
    Q_INVOKABLE QString authorizedUrl(const QString &path,
                                      const QString &connectionId = QString()) const;

    /**
     * Адрес потока событий подключения.
     *
     * Поток открывается долгоживущим запросом, поэтому токен идёт
     * параметром: так адрес остаётся обычной строкой, а соединение
     * можно переоткрыть при обрыве.
     */
    Q_INVOKABLE QString liveStreamUrl(const QString &connectionId = QString()) const;
    Q_INVOKABLE QVariantMap camera(const QString &cameraKey) const;
    /** Поддерживает ли камера поворот: по этому признаку показываем пульт. */
    Q_INVOKABLE bool cameraPtz(const QString &cameraKey) const;
    /** Имя камеры для заголовков окон; пусто, если камеры нет. */
    Q_INVOKABLE QString cameraName(const QString &cameraKey) const;

    /** Сохранённые позиции выбранной камеры. */
    Q_PROPERTY(QVariantList ptzPresets READ ptzPresets NOTIFY ptzChanged)
    /** Причина отказа камеры: «нет права», «камера не ответила». */
    Q_PROPERTY(QString ptzError READ ptzError NOTIFY ptzChanged)
    /** Идёт запрос к камере — интерфейс блокирует кнопки на это время. */
    Q_PROPERTY(bool ptzBusy READ ptzBusy NOTIFY ptzChanged)

    /**
     * Движение камеры.
     *
     * Скорости по осям в диапазоне -1..1 (0 — не двигаться по этой оси),
     * длительность — сколько миллисекунд камера движется. Камера сама
     * остановится, поэтому клиенту не нужно посылать остановку после
     * каждого нажатия; явная остановка нужна для возврата и аварий.
     */
    Q_INVOKABLE void ptzMove(const QString &cameraId, double pan, double tilt,
                             double zoom, int durationMs);
    Q_INVOKABLE void ptzStop(const QString &cameraId);

    /**
     * Скорость пульта и длительность шага — свои у каждой камеры.
     *
     * Камеры очень разные: где-то шаг при полной скорости — заметный
     * сдвиг, а на скоростной поворотной это уже половина прохода, и
     * довести камеру до нужного места было невозможно. Настройка хранится
     * на рабочем месте, а не на сервере: это привычка оператора, а не
     * свойство камеры.
     */
    Q_INVOKABLE double ptzSpeed(const QString &cameraKey) const;
    Q_INVOKABLE int ptzStepMs(const QString &cameraKey) const;
    /** Скорость 0.1..1 (доля от максимальной). Значение применяется к ptzMove. */
    Q_INVOKABLE void setPtzSpeed(const QString &cameraKey, double speed);
    /** Длительность шага, миллисекунды (0.1..1.5 с). */
    Q_INVOKABLE void setPtzStepMs(const QString &cameraKey, int stepMs);
    /** Перечитывает список сохранённых позиций камеры. */
    Q_INVOKABLE void refreshPtzPresets(const QString &cameraId);
    /** Переход к сохранённой позиции по её метке. */
    Q_INVOKABLE void ptzGotoPreset(const QString &cameraId, const QString &token);

    QVariantList ptzPresets() const { return m_ptzPresets; }
    QString ptzError() const { return m_ptzError; }
    bool ptzBusy() const { return m_ptzBusy; }

    /**
     * Сведения о звуке камеры: есть ли микрофон и включён ли динамик.
     *
     * Нужны, чтобы не показывать кнопки там, где звука нет вовсе: в парке
     * есть камеры без микрофона, и кнопка «Звук» на них только сбивала бы
     * с толку. Поля: has_microphone, enabled, speaker_enabled.
     */
    Q_PROPERTY(QVariantMap cameraAudio READ cameraAudio NOTIFY cameraAudioChanged)
    /** Идёт ли передача звука оператора на камеру. */
    Q_PROPERTY(bool talkActive READ talkActive NOTIFY talkChanged)
    /**
     * Причина отказа чтения настроек звука.
     *
     * Отдельно от lastError: тот про вход. Без этого текста отсутствие
     * кнопок звука объяснить было нечем — в журнале причина была, а в окне
     * выглядело как недоработка.
     */
    Q_PROPERTY(QString audioError READ audioError NOTIFY cameraAudioChanged)
    /** Причина отказа разговора: «нет права», «камера не принимает звук». */
    Q_PROPERTY(QString talkError READ talkError NOTIFY talkChanged)

    QVariantMap cameraAudio() const { return m_cameraAudio; }
    bool talkActive() const { return m_talkActive; }
    QString talkError() const { return m_talkError; }
    /** Причина, по которой не удалось прочитать настройки звука. */
    QString audioError() const { return m_audioError; }

    /** Перечитывает сведения о звуке камеры. */
    Q_INVOKABLE void refreshCameraAudio(const QString &cameraId);

    /**
     * Начинает передачу звука оператора на динамик камеры.
     *
     * Сервер поднимает ffmpeg, который читает сырой PCM и публикует его
     * в поток камеры через обратный канал (ONVIF/RTSP backchannel).
     * Клиент кодированием не занимается: это работа сервера.
     */
    Q_INVOKABLE void talkStart(const QString &cameraId);
    Q_INVOKABLE void talkStop(const QString &cameraId);

    /**
     * Отправляет порцию звука оператора.
     *
     * Тело — сырые PCM s16le с частотой из talkStart; это поток байт,
     * а не структура, поэтому Content-Type октетный. Вызывается из
     * C++ (см. TalkSession), в QML байты не гоняем.
     */
    void talkSendChunk(const QString &cameraId, const QByteArray &pcm);

    /**
     * Причина, по которой камера не открывается.
     *
     * Заполняется, когда сервер отказал в параметрах потока: чаще всего
     * это удалённая камера, оставшаяся в сохранённой раскладке. Без такого
     * текста ячейка просто оставалась чёрной, а причина виднелась только
     * в журнале.
     */
    Q_INVOKABLE QString cameraError(const QString &cameraId) const;

    /**
     * Запрашивает у сервера параметры потока камеры (адрес медиасервера,
     * пути, учётные данные).
     *
     * Так клиент не хранит логин внешнего RTSP и не собирает адрес из
     * внутренних имён go2rtc: сервер сам решает, под каким адресом камера
     * доступна снаружи, и проверяет право на её просмотр.
     */
    Q_INVOKABLE void prepareStream(const QString &cameraId);
    int streamsRevision() const { return m_streamsRevision; }
    /**
     * Настройки аналитики камеры — как их отдаёт сервер.
     *
     * Карта целиком, а не разобранная структура: полей много (зоны,
     * пороги, правила номеров, фильтры точности), и редактор в клиенте
     * меняет только часть из них. Лишние поля при сохранении уезжают
     * обратно нетронутыми — иначе настройка, которой в клиенте нет,
     * стёрлась бы при первом же сохранении.
     */
    Q_PROPERTY(QVariantMap detectionSettings READ detectionSettings NOTIFY detectionChanged)
    Q_PROPERTY(bool detectionBusy READ detectionBusy NOTIFY detectionBusyChanged)
    /** Причина отказа: нет права, камера не ответила, сервер отверг поля. */
    Q_PROPERTY(QString detectionError READ detectionError NOTIFY detectionChanged)

    QVariantMap detectionSettings() const { return m_detectionSettings; }
    bool detectionBusy() const { return m_detectionBusy; }
    QString detectionError() const { return m_detectionError; }

    /** Читает настройки аналитики камеры. */
    Q_INVOKABLE void loadDetection(const QString &cameraKey);
    /**
     * Сохраняет настройки аналитики.
     *
     * Отправляется весь документ, а не отдельные поля: сервер ждёт
     * массив чёрных зон и пороги по классам всегда, и без них настройки
     * просто стёрлись бы.
     */
    Q_INVOKABLE void saveDetection(const QString &cameraKey, const QVariantMap &settings);

    /** Авто-возврат камеры в домашнее положение: [enabled, home_preset, ...]. */
    Q_PROPERTY(QVariantMap ptzAutoSettings READ ptzAutoSettings NOTIFY ptzSettingsChanged)
    /** Слежение камеры за целью: [enabled, target_classes, speed, ...]. */
    Q_PROPERTY(QVariantMap ptzTrackSettings READ ptzTrackSettings NOTIFY ptzSettingsChanged)
    Q_PROPERTY(QString ptzSettingsError READ ptzSettingsError NOTIFY ptzSettingsChanged)

    QVariantMap ptzAutoSettings() const { return m_ptzAutoSettings; }
    QVariantMap ptzTrackSettings() const { return m_ptzTrackSettings; }

    /**
     * Отчёты по камере за период: пересечения линии, посетители и
     * тепловая карта.
     *
     * Три карты, а не одна: сервер отдаёт их разными запросами и считает
     * по-разному, а сводке на экране нужны все три сразу. Карты — как
     * пришло с сервера: полей немного, и разбирать их в C++ незачем.
     */
    Q_PROPERTY(QVariantMap reportCrossings READ reportCrossings NOTIFY reportChanged)
    Q_PROPERTY(QVariantMap reportVisitors READ reportVisitors NOTIFY reportChanged)
    Q_PROPERTY(QVariantMap reportHeatmap READ reportHeatmap NOTIFY reportChanged)
    Q_PROPERTY(bool reportBusy READ reportBusy NOTIFY reportBusyChanged)
    /** Причина отказа: нет права на камеру, сервер не ответил. */
    Q_PROPERTY(QString reportError READ reportError NOTIFY reportChanged)

    QVariantMap reportCrossings() const { return m_reportCrossings; }
    QVariantMap reportVisitors() const { return m_reportVisitors; }
    QVariantMap reportHeatmap() const { return m_reportHeatmap; }
    bool reportBusy() const { return m_reportBusy; }
    QString reportError() const { return m_reportError; }

    /**
     * Читает сводку по камере за период.
     *
     * Период — в часах: сутки, неделя, месяц. Ответы приходят по одному,
     * а показать их надо вместе, поэтому окно смотрит на reportBusy.
     */
    Q_INVOKABLE void loadCameraReport(const QString &cameraKey, int hours);
    QString ptzSettingsError() const { return m_ptzSettingsError; }

    Q_INVOKABLE void loadPtzAuto(const QString &cameraKey);
    Q_INVOKABLE void savePtzAuto(const QString &cameraKey, const QVariantMap &settings);
    Q_INVOKABLE void loadPtzTrack(const QString &cameraKey);
    Q_INVOKABLE void savePtzTrack(const QString &cameraKey, const QVariantMap &settings);
    /** Список планов помещений (без расстановки). */
    Q_INVOKABLE void refreshPlans();

    /**
     * Открывает план: тянет расстановку устройств с их состоянием.
     *
     * Состояние берётся на момент открытия. Канал тревог появится
     * позже (этап 4 плана) — тогда состояние будет обновляться само,
     * а пока оператор перечитывает план повторным выбором.
     */
    Q_INVOKABLE void openPlan(const QString &planId);

    /**
     * Адрес подложки плана.
     *
     * Токен идёт параметром запроса: элемент Image в QML не умеет
     * добавлять заголовок Authorization к запросу картинки. Сервер
     * принимает токен и из `?token=`, и из `?jwt=`.
     */
    Q_INVOKABLE QString planImageUrl(const QString &planId) const;

    /** Адрес медиасервера и учётные данные внешнего RTSP. */
    Q_INVOKABLE void setMediaServer(const QString &host, int rtspPort,
                                    const QString &user, const QString &password);
    Q_INVOKABLE QString mediaServerHost() const;
    Q_INVOKABLE int mediaServerPort() const;

    /**
     * Архив: какие сутки месяца вообще есть у камеры.
     *
     * Список дней, а не флаг «есть записи»: по нему календарь помечает
     * сутки и показывает, сколько на них записи, — оператору важно
     * отличать «записей нет» от «записи есть, но одна».
     */
    Q_PROPERTY(QVariantList archiveDays READ archiveDays NOTIFY archiveDaysChanged)
    /**
     * Записи выбранных суток.
     *
     * Поля элемента: id, startMs, endMs, startRatio, endRatio, path,
     * trigger, protected. Доли — от полуночи суток камеры, их же считает
     * сервер, чтобы шкала не пересчитывала время по-своему.
     */
    Q_PROPERTY(QVariantList archiveItems READ archiveItems NOTIFY archiveDayChanged)
    /**
     * Отметки обнаружений на шкале: class, kind, count, startRatio, endRatio.
     *
     * Отдельно от записей: запись идёт всё время, а отметка показывает,
     * на что смотреть, — по ней оператор и попадает в нужную секунду.
     */
    Q_PROPERTY(QVariantList archiveMarks READ archiveMarks NOTIFY archiveDayChanged)
    /** Начало и конец суток шкалы в миллисекундах эпохи. */
    Q_PROPERTY(qint64 archiveDayStartMs READ archiveDayStartMs NOTIFY archiveDayChanged)
    Q_PROPERTY(qint64 archiveDayEndMs READ archiveDayEndMs NOTIFY archiveDayChanged)
    /** Смещение пояса камеры, секунды: по нему подписываем шкалу. */
    Q_PROPERTY(int archiveTzOffsetSec READ archiveTzOffsetSec NOTIFY archiveDayChanged)
    Q_PROPERTY(bool archiveBusy READ archiveBusy NOTIFY archiveBusyChanged)
    /**
     * Причина, по которой архив не открылся: «нет права», «сеть».
     *
     * Отдельно от lastError: тот показывается в окне входа.
     */
    Q_PROPERTY(QString archiveError READ archiveError NOTIFY archiveDayChanged)

    QVariantList archiveDays() const { return m_archiveDays; }
    QVariantList archiveItems() const { return m_archiveItems; }
    QVariantList archiveMarks() const { return m_archiveMarks; }
    qint64 archiveDayStartMs() const { return m_archiveDayStartMs; }
    qint64 archiveDayEndMs() const { return m_archiveDayEndMs; }
    int archiveTzOffsetSec() const { return m_archiveTzOffsetSec; }
    bool archiveBusy() const { return m_archiveBusy; }
    QString archiveError() const { return m_archiveError; }

    /**
     * Читает календарь месяца: какие сутки у камеры есть.
     *
     * Месяц передаём годом и номером, а не готовыми датами: границы месяца
     * считает C++, чтобы интерфейс не занимался арифметикой дат.
     */
    Q_INVOKABLE void loadArchiveMonth(const QString &cameraId, int year, int month);
    /** Читает записи и отметки одних суток. Дата — «ГГГГ-ММ-ДД». */
    Q_INVOKABLE void loadArchiveDay(const QString &cameraId, const QString &date);
    /**
     * Адрес потока живых рамок детекций камеры.
     *
     * Токен — параметром запроса: поток читает готовый адрес без
     * заголовков (см. TrackStream).
     */
    Q_INVOKABLE QString tracksStreamUrl(const QString &cameraId) const;
    /**
     * Адрес файла записи для проигрывателя.
     *
     * Токен идёт параметром запроса: конвейер GStreamer берёт адрес целиком
     * и заголовков не добавляет. Сервер — по ключу камеры: запись лежит
     * на том сервере, чья это камера.
     */
    Q_INVOKABLE QString archiveFileUrl(const QString &cameraKey, const QString &filePath) const;

    /**
     * Адрес кадра записи на момент времени — для превью на шкале.
     *
     * Кадр вырезает сервер (ffmpeg), наружу отдаётся маленький JPEG.
     * Токен — в строке запроса: картинку в QML грузит элемент Image,
     * а он заголовков не добавляет.
     */
    Q_INVOKABLE QString archiveFrameUrl(const QString &cameraKey, const QString &filePath,
                                        double seconds) const;

    /**
     * Поиск по архиву: описание кадра, номер или имя.
     *
     * Ищет по всем камерам, к которым есть доступ: оператор обычно помнит
     * «когда и что», а не «на какой камере». Период задаётся датами
     * включительно — в сутки такой поиск почти никогда не укладывается.
     */
    Q_INVOKABLE void searchArchive(const QString &query, const QString &fromDate,
                                   const QString &toDate);
    /** Найденные события поиска: время, камера, подпись и что совпало. */
    Q_PROPERTY(QVariantList archiveSearchResults READ archiveSearchResults NOTIFY archiveSearchChanged)
    Q_PROPERTY(bool archiveSearchBusy READ archiveSearchBusy NOTIFY archiveSearchBusyChanged)
    /** Всего найдено (выдача приходит частями) и причина отказа. */
    Q_PROPERTY(int archiveSearchTotal READ archiveSearchTotal NOTIFY archiveSearchChanged)
    Q_PROPERTY(QString archiveSearchError READ archiveSearchError NOTIFY archiveSearchChanged)

    QVariantList archiveSearchResults() const { return m_archiveSearchResults; }
    bool archiveSearchBusy() const { return m_archiveSearchBusy; }
    int archiveSearchTotal() const { return m_archiveSearchTotal; }
    QString archiveSearchError() const { return m_archiveSearchError; }

    /**
     * События одних суток одной камеры.
     *
     * Отдельно от шкалы: шкала знает только время и класс, а оператору
     * нужно слово — что это было и с каким номером.
     */
    Q_INVOKABLE void loadArchiveEvents(const QString &cameraId, qint64 fromMs, qint64 toMs);
    Q_PROPERTY(QVariantList archiveDayEvents READ archiveDayEvents NOTIFY archiveDayEventsChanged)
    QVariantList archiveDayEvents() const { return m_archiveDayEvents; }

    /**
     * Закладки в архиве: моменты, к которым оператор возвращается.
     *
     * Поля элемента: id, timeMs, comment, author. Момент хранится как
     * время, а не доля суток: закладка остаётся на своём месте и при
     * другом поясе на рабочем месте.
     */
    Q_PROPERTY(QVariantList archiveBookmarks READ archiveBookmarks NOTIFY archiveBookmarksChanged)
    QVariantList archiveBookmarks() const { return m_archiveBookmarks; }

    /** Читает закладки камеры за отрезок времени (обычно — за сутки). */
    Q_INVOKABLE void loadArchiveBookmarks(const QString &cameraKey, qint64 fromMs, qint64 toMs);
    /** Ставит закладку на момент времени с пояснением. */
    Q_INVOKABLE void addArchiveBookmark(const QString &cameraKey, qint64 absMs,
                                        const QString &comment);
    /** Убирает закладку. */
    Q_INVOKABLE void removeArchiveBookmark(const QString &id);

    /**
     * Скачивает вырезанный фрагмент записи в файл.
     *
     * Вырезку делает сервер (ffmpeg): только он знает, где лежит запись
     * и умеет читать её из хранилища. Клиент лишь просит границы в
     * секундах от начала файла и сохраняет готовый mp4.
     */
    Q_INVOKABLE void downloadClip(const QString &cameraKey, const QString &filePath,
                                  double fromSec, double toSec,
                                  const QString &directory, const QString &name);
    Q_PROPERTY(bool clipBusy READ clipBusy NOTIFY clipChanged)
    Q_PROPERTY(QString clipError READ clipError NOTIFY clipChanged)
    /** Путь сохранённого фрагмента: показывается оператору. */
    Q_PROPERTY(QString clipPath READ clipPath NOTIFY clipChanged)

    bool clipBusy() const { return m_clipBusy; }
    QString clipError() const { return m_clipError; }
    QString clipPath() const { return m_clipPath; }

signals:
    void busyChanged();
    void authenticatedChanged();
    void userChanged();
    void camerasChanged();
    void lastErrorChanged();
    void serverChanged();
    void streamsChanged();
    void plansChanged();
    void planChanged();
    void planBusyChanged();
    /** Изменилось состояние пульта PTZ (пресеты, ошибка, занятость). */
    void ptzChanged();
    void cameraAudioChanged();
    void talkChanged();
    /** Изменился список подключений или активное подключение. */
    void connectionsChanged();
    /** Изменились настройки аналитики камеры. */
    void detectionChanged();
    void detectionBusyChanged();
    /** Изменились настройки авто-возврата и слежения камеры. */
    void ptzSettingsChanged();
    /** Изменилась скорость или шаг пульта PTZ. */
    void ptzPaceChanged();
    /** Пришла сводка по камере (или отказ). */
    void reportChanged();
    void reportBusyChanged();
    /** Изменились закладки архива. */
    void archiveBookmarksChanged();
    /** Изменилось состояние выгрузки фрагмента записи. */
    void clipChanged();
    /** Изменился календарь архива за месяц. */
    void archiveDaysChanged();
    /** Изменились записи и отметки выбранных суток. */
    void archiveDayChanged();
    void archiveBusyChanged();
    /** Пришла выдача поиска по архиву. */
    void archiveSearchChanged();
    void archiveSearchBusyChanged();
    /** Пришёл список событий суток. */
    void archiveDayEventsChanged();

private:
    /**
     * Одно подключение к серверу: адрес, учётная запись, токен и всё, что
     * к нему относится.
     *
     * Структурой, а не набором полей класса: состояния у серверов
     * независимые — свой токен, свои права, свой список камер и свои
     * адреса потоков.
     */
    struct Connection {
        QString id;
        /** Подпись, которую задал оператор. Пусто — показываем адрес. */
        QString name;
        QString url;      // без завершающего слэша
        QString user;
        QString password; // открытым текстом (см. saveCredentials)
        QString token;
        QStringList permissions;
        QVariantList cameras;                 // как пришло с сервера, без ключей
        QHash<QString, QString> mainUrls;     // камера → адрес основного потока
        QHash<QString, QString> subUrls;
        QHash<QString, QString> cameraErrors;
        QString mediaHost;
        int mediaPort = 9784;
        QString mediaUser;
        QString mediaPassword;

        bool authenticated() const { return !token.isEmpty(); }
        /**
         * Подпись для списка: имя, а если его не задали — адрес без схемы.
         *
         * «http://» в списке камер только мешает: адрес и так узнаётся по
         * хосту и порту.
         */
        QString title() const
        {
            if (!name.isEmpty()) {
                return name;
            }
            QString plain = url;
            plain.remove(QStringLiteral("http://"));
            plain.remove(QStringLiteral("https://"));
            return plain;
        }
    };

    void setBusy(bool value);
    void setError(const QString &message);

    Connection *connection(const QString &id);
    const Connection *connection(const QString &id) const;
    Connection &active();
    const Connection &active() const;
    /** Подключение по ключу камеры; пустой ключ — активное. */
    Connection *connectionOfKey(const QString &cameraKey);
    const Connection *connectionOfKey(const QString &cameraKey) const;
    /** Идентификатор камеры из ключа «подключение|камера». */
    static QString cameraOfKey(const QString &cameraKey);
    /** Идентификатор подключения из ключа. */
    QString connectionIdOfKey(const QString &cameraKey) const;
    static QString makeKey(const QString &connectionId, const QString &cameraId);

    void loadProfile();
    void loadConnections();
    void storeConnections();
    /**
     * Поднимает вход по сохранённым данным всех подключений.
     *
     * Токен живёт сутки: где он ещё годен — сразу читаем камеры, где
     * просрочен, но есть логин с паролем — входим заново. Оператор не
     * должен видеть форму входа из-за истёкшего срока.
     */
    void restoreSession();
    /** Пересобирает объединённый список камер с ключами. */
    void rebuildCameras();
    void loadCamerasFor(const QString &connectionId);
    void refreshPermissionsFor(const QString &connectionId);
    /**
     * Вход в подключение — по введённым или сохранённым данным.
     *
     * Токен живёт сутки, а обновить его на сервере нечем (эндпоинта
     * refresh нет), поэтому без входа сохранёнными данными оператору
     * пришлось бы заводить сервер заново.
     */
    void startLogin(const QString &connectionId, const QString &user, const QString &password);
    /** Заводит подключение и возвращает его идентификатор. */
    QString addConnectionEntry(const QString &name, const QString &server,
                               const QString &user, const QString &password);
    /** Повторный вход сохранёнными данными — после отказа 401. */
    void reauthenticate(const QString &connectionId);
    /** Проверяет срок действия токена по полю exp (без проверки подписи). */
    static bool tokenExpired(const QString &token);
    void setPlanBusy(bool value);
    void setPtzBusy(bool value);
    void setPtzError(const QString &message);
    /** Отправляет запрос к PTZ и разбирает ответ единообразно. */
    void ptzRequest(const QString &cameraKey, const QString &path, const QByteArray &body);
    /** PATCH JSON на сервер камеры: общий путь для настроек аналитики. */
    void patchCamera(const QString &cameraKey, const QString &path,
                     const QJsonObject &body,
                     const std::function<void(const QJsonDocument &)> &done,
                     const std::function<void(const QString &)> &failed);
    void handleReply(QNetworkReply *reply, const std::function<void(const QJsonDocument &)> &done,
                     const QString &connectionId);
    /**
     * Один из запросов сводки по камере.
     *
     * Ответ кладётся в свою карту по имени поля (`crossings`, `visitors`,
     * `heatmap`); запросы уходят разом, поэтому три почти одинаковых
     * функции заменены одной с именем поля.
     */
    void requestReport(const QString &url, const QString &token, quint64 generation,
                       const QString &field);

    QNetworkAccessManager m_net;
    QList<Connection> m_connections;
    QString m_activeId;
    /** Объединённый список камер всех подключений (с ключами). */
    QVariantList m_cameras;

    QString m_lastError;
    bool m_busy = false;

    // Признак уже идущего повторного входа по подключению: без него каждый
    // запрос с 401 запускал бы свой вход, и они бы размножились.
    QHash<QString, bool> m_reloginInFlight;

    int m_streamsRevision = 0;

    QVariantList m_plans;
    QString m_currentPlanId;
    QString m_currentPlanName;
    bool m_planHasImage = false;
    QVariantList m_planPoints;
    bool m_planBusy = false;
    QString m_planError;

    // Пульт PTZ относится к одной камере: список пресетов перезаписывается
    // при открытии другой камеры — держать их все в памяти незачем.
    QVariantList m_ptzPresets;
    QString m_ptzError;
    bool m_ptzBusy = false;

    QVariantMap m_cameraAudio;
    bool m_talkActive = false;
    QString m_talkError;
    /** Текст отказа при чтении настроек звука — показывается в окне камеры. */
    QString m_audioError;

    // Настройки аналитики и слежения: карты целиком, как их отдаёт сервер.
    QVariantMap m_detectionSettings;
    bool m_detectionBusy = false;
    QString m_detectionError;
    QVariantMap m_ptzAutoSettings;
    QVariantMap m_ptzTrackSettings;
    QString m_ptzSettingsError;

    // Архив. Сутки и записи держим раздельно: календарь перечитывают при
    // смене месяца, а шкала — при выборе дня, и это разные запросы.
    QVariantList m_archiveDays;
    QVariantList m_archiveItems;
    QVariantList m_archiveMarks;
    qint64 m_archiveDayStartMs = 0;
    qint64 m_archiveDayEndMs = 0;
    int m_archiveTzOffsetSec = 0;
    bool m_archiveBusy = false;
    QString m_archiveError;
    QVariantList m_archiveSearchResults;
    bool m_archiveSearchBusy = false;
    int m_archiveSearchTotal = 0;
    QString m_archiveSearchError;
    QVariantList m_archiveDayEvents;
    QVariantList m_archiveBookmarks;

    // Сводка по камере: три карты одного периода и счётчик неотвеченных
    // запросов. Поколение запроса отбрасывает ответы, когда период уже
    // переключили: иначе на экране оказались бы числа за прошлый срок.
    QVariantMap m_reportCrossings;
    QVariantMap m_reportVisitors;
    QVariantMap m_reportHeatmap;
    bool m_reportBusy = false;
    int m_reportPending = 0;
    quint64 m_reportGeneration = 0;
    QString m_reportError;
    bool m_clipBusy = false;
    QString m_clipError;
    QString m_clipPath;
};
