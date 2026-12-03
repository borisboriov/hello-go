/**
 * Google Таблица как интерфейс системы аналитики личных трат.
 *
 * Лист «Ввод»: одна строка — один расход. Сумма вводится в рублях и переводится
 * в целые копейки только здесь, на границе интерфейса; API работает в копейках.
 * Лист «Отчёт»: период в B1:B2, ниже — категории, суммы, лимиты, проценты и итог.
 *
 * Адрес API и токен хранятся в UserProperties — личных свойствах пользователя
 * скрипта, которые не видны другим редакторам таблицы. Пароль не сохраняется.
 */

var INPUT_SHEET = 'Ввод';
var REPORT_SHEET = 'Отчёт';
var INPUT_HEADER = ['Дата (ГГГГ-ММ-ДД)', 'Категория', 'Сумма, ₽', 'Описание', 'Статус'];
var REPORT_HEADER = ['Категория', 'Расход, ₽', 'Лимит, ₽', 'Использовано лимита, %'];
var REPORT_FIRST_ROW = 5;

function onOpen() {
  SpreadsheetApp.getUi()
    .createMenu('Траты')
    .addItem('Отправить выбранную строку расхода', 'sendSelectedExpense')
    .addItem('Загрузить отчёт за период', 'loadReport')
    .addSeparator()
    .addItem('Войти…', 'showLogin')
    .addItem('Адрес API…', 'configureApi')
    .addItem('Подготовить листы', 'setupSheets')
    .addItem('Выйти', 'logout')
    .addToUi();
}

// ---------- Настройка и вход ----------

function configureApi() {
  var ui = SpreadsheetApp.getUi();
  var current = PropertiesService.getUserProperties().getProperty('API_URL') || '';
  var answer = ui.prompt('Адрес API', 'HTTPS-адрес Gateway без завершающего «/», например https://cashapp.example.com\nТекущий: ' + (current || 'не задан'), ui.ButtonSet.OK_CANCEL);
  if (answer.getSelectedButton() !== ui.Button.OK) return;
  var url = answer.getResponseText().trim().replace(/\/+$/, '');
  if (!/^https:\/\/[^\s/]+/.test(url)) {
    ui.alert('Нужен адрес вида https://… — Apps Script не может обращаться к localhost и обычному HTTP.');
    return;
  }
  PropertiesService.getUserProperties().setProperty('API_URL', url);
  var ping = UrlFetchApp.fetch(url + '/ping', { muteHttpExceptions: true });
  ui.alert(ping.getResponseCode() === 200 ? 'Адрес сохранён, /ping отвечает.' : 'Адрес сохранён, но /ping вернул ' + ping.getResponseCode() + '.');
}

function showLogin() {
  apiUrl_();
  var html = HtmlService.createHtmlOutputFromFile('Login').setWidth(320).setHeight(270);
  SpreadsheetApp.getUi().showModalDialog(html, 'Вход в систему аналитики трат');
}

/** Вызывается из диалога Login.html. Ошибка показывается в диалоге. */
function login(email, password, register) {
  var base = apiUrl_();
  if (register) {
    var created = fetchJson_('post', base + '/api/auth/register', { email: email, password: password }, null);
    if (created.code !== 201) throw new Error(errorText_(created));
  }
  var result = fetchJson_('post', base + '/api/auth/login', { email: email, password: password }, null);
  if (result.code !== 200) throw new Error(errorText_(result));
  var props = PropertiesService.getUserProperties();
  props.setProperty('TOKEN', result.body.access_token);
  props.setProperty('TOKEN_EXPIRES_AT', String(result.body.expires_at));
  props.setProperty('EMAIL', email.trim().toLowerCase());
  SpreadsheetApp.getActive().toast('Вы вошли как ' + email + '. Токен действует до ' + new Date(result.body.expires_at * 1000).toLocaleString('ru-RU') + '.', 'Траты', 8);
}

function logout() {
  var props = PropertiesService.getUserProperties();
  props.deleteProperty('TOKEN');
  props.deleteProperty('TOKEN_EXPIRES_AT');
  props.deleteProperty('EMAIL');
  SpreadsheetApp.getActive().toast('Токен удалён.', 'Траты', 5);
}

function setupSheets() {
  var book = SpreadsheetApp.getActive();
  var input = book.getSheetByName(INPUT_SHEET) || book.insertSheet(INPUT_SHEET);
  input.getRange(1, 1, 1, INPUT_HEADER.length).setValues([INPUT_HEADER]).setFontWeight('bold');
  input.setFrozenRows(1);
  input.getRange('A2:A').setNumberFormat('yyyy-mm-dd');
  input.getRange('C2:C').setNumberFormat('0.00');
  input.setColumnWidth(4, 260);
  input.setColumnWidth(5, 380);

  var report = book.getSheetByName(REPORT_SHEET) || book.insertSheet(REPORT_SHEET);
  report.getRange('A1:A2').setValues([['С (ГГГГ-ММ-ДД)'], ['По (ГГГГ-ММ-ДД)']]).setFontWeight('bold');
  report.getRange('B1:B2').setNumberFormat('yyyy-mm-dd');
  if (!report.getRange('B1').getValue()) {
    var now = new Date();
    report.getRange('B1').setValue(new Date(now.getFullYear(), now.getMonth(), 1));
    report.getRange('B2').setValue(new Date(now.getFullYear(), now.getMonth() + 1, 0));
  }
  report.getRange(REPORT_FIRST_ROW - 1, 1, 1, REPORT_HEADER.length).setValues([REPORT_HEADER]).setFontWeight('bold');
  report.setColumnWidth(1, 200);
  report.setColumnWidth(4, 190);
  book.toast('Листы «' + INPUT_SHEET + '» и «' + REPORT_SHEET + '» готовы.', 'Траты', 5);
}

// ---------- Отправка расхода ----------

function sendSelectedExpense() {
  var ui = SpreadsheetApp.getUi();
  var sheet = SpreadsheetApp.getActiveSheet();
  if (sheet.getName() !== INPUT_SHEET) {
    ui.alert('Выделите строку расхода на листе «' + INPUT_SHEET + '».');
    return;
  }
  var row = sheet.getActiveRange().getRow();
  if (row < 2) {
    ui.alert('Выделите строку с данными, а не заголовок.');
    return;
  }
  var values = sheet.getRange(row, 1, 1, INPUT_HEADER.length).getValues()[0];
  var statusCell = sheet.getRange(row, 5);
  if (String(values[4]).indexOf('✓') === 0) {
    var again = ui.alert('Строка ' + row + ' уже отправлена', 'Отправить её ещё раз как новый расход?', ui.ButtonSet.YES_NO);
    if (again !== ui.Button.YES) return;
  }
  var expense;
  try {
    expense = {
      date: formatDate_(values[0]),
      category: String(values[1]).trim(),
      amount: rublesToKopecks_(values[2]),
      description: String(values[3]).trim()
    };
    if (!expense.category) throw new Error('не указана категория');
  } catch (e) {
    statusCell.setValue('Ошибка: ' + e.message).setFontColor('#b00020');
    return;
  }
  var result;
  try {
    result = api_('post', '/api/transactions', expense);
  } catch (e) {
    statusCell.setValue('Ошибка: ' + e.message).setFontColor('#b00020');
    return;
  }
  if (result.code === 201) {
    var tx = result.body;
    statusCell.setValue('✓ записано: id ' + tx.id + ', ' + kopecksToText_(tx.amount) + ' ₽ (' + tx.amount + ' коп.), ' + tx.date)
      .setFontColor('#1b5e20');
    SpreadsheetApp.getActive().toast('Расход ' + kopecksToText_(tx.amount) + ' ₽ в категории «' + tx.category + '» сохранён.', 'Траты', 5);
    return;
  }
  var message = result.code === 409 ? 'превышен лимит категории, расход не записан' : errorText_(result);
  statusCell.setValue('Ошибка ' + result.code + ': ' + message).setFontColor('#b00020');
}

// ---------- Отчёт ----------

function loadReport() {
  var book = SpreadsheetApp.getActive();
  var sheet = book.getSheetByName(REPORT_SHEET);
  if (!sheet) {
    setupSheets();
    sheet = book.getSheetByName(REPORT_SHEET);
  }
  var from, to;
  try {
    from = formatDate_(sheet.getRange('B1').getValue());
    to = formatDate_(sheet.getRange('B2').getValue());
  } catch (e) {
    SpreadsheetApp.getUi().alert('Укажите даты периода в B1 и B2: ' + e.message);
    return;
  }
  var result;
  try {
    result = api_('get', '/api/reports/summary?from=' + encodeURIComponent(from) + '&to=' + encodeURIComponent(to));
  } catch (e) {
    SpreadsheetApp.getUi().alert(e.message);
    return;
  }
  if (result.code !== 200) {
    SpreadsheetApp.getUi().alert('Отчёт не загружен (' + result.code + '): ' + errorText_(result));
    return;
  }
  var report = result.body;
  var last = Math.max(sheet.getLastRow(), REPORT_FIRST_ROW);
  sheet.getRange(REPORT_FIRST_ROW, 1, last - REPORT_FIRST_ROW + 1, REPORT_HEADER.length).clearContent().setFontWeight('normal');
  var rows = report.categories.map(function (c) {
    return [
      c.category,
      c.amount / 100,
      c.limit === null ? 'нет лимита' : c.limit / 100,
      c.limit_percent === null ? '—' : c.limit_percent
    ];
  });
  rows.push(['Итого', report.total / 100, '', '']);
  var range = sheet.getRange(REPORT_FIRST_ROW, 1, rows.length, REPORT_HEADER.length).setValues(rows);
  range.offset(0, 1, rows.length, 2).setNumberFormat('#,##0.00');
  range.offset(0, 3, rows.length, 1).setNumberFormat('0.00');
  sheet.getRange(REPORT_FIRST_ROW + rows.length - 1, 1, 1, 2).setFontWeight('bold');
  sheet.getRange('A3').setValue('Загружено ' + Utilities.formatDate(new Date(), book.getSpreadsheetTimeZone(), 'yyyy-MM-dd HH:mm:ss') +
    ' за ' + report.from + ' — ' + report.to + '. Суммы в рублях, проценты — расход / лимит × 100.');
  book.toast('Отчёт: ' + report.categories.length + ' категорий, итого ' + kopecksToText_(report.total) + ' ₽.', 'Траты', 5);
}

// ---------- HTTP ----------

function apiUrl_() {
  var url = PropertiesService.getUserProperties().getProperty('API_URL');
  if (!url) throw new Error('Сначала задайте адрес API: меню «Траты» → «Адрес API…».');
  return url;
}

function api_(method, path, payload) {
  var props = PropertiesService.getUserProperties();
  var token = props.getProperty('TOKEN');
  var expires = Number(props.getProperty('TOKEN_EXPIRES_AT') || 0);
  if (!token || expires * 1000 <= Date.now()) {
    throw new Error('Нужно войти: меню «Траты» → «Войти…».');
  }
  var result = fetchJson_(method, apiUrl_() + path, payload, token);
  if (result.code === 401) {
    props.deleteProperty('TOKEN');
    throw new Error('Токен отклонён (' + errorText_(result) + '). Войдите снова: меню «Траты» → «Войти…».');
  }
  return result;
}

function fetchJson_(method, url, payload, token) {
  var options = { method: method, muteHttpExceptions: true, headers: {} };
  if (token) options.headers.Authorization = 'Bearer ' + token;
  if (payload !== undefined && payload !== null) {
    options.contentType = 'application/json';
    options.payload = JSON.stringify(payload);
  }
  var response = UrlFetchApp.fetch(url, options);
  var text = response.getContentText();
  var body = null;
  try {
    body = JSON.parse(text);
  } catch (e) {
    body = { error: text.slice(0, 200) };
  }
  return { code: response.getResponseCode(), body: body };
}

function errorText_(result) {
  return result.body && result.body.error ? result.body.error : 'HTTP ' + result.code;
}

// ---------- Преобразования ----------

/** Рубли из ячейки (число или текст «1 234,56») → целые копейки. */
function rublesToKopecks_(value) {
  var number = typeof value === 'number' ? value : Number(String(value).replace(/[\s ₽]/g, '').replace(',', '.'));
  if (!isFinite(number) || number <= 0) throw new Error('сумма в рублях должна быть положительным числом');
  var kopecks = Math.round(number * 100);
  if (Math.abs(number * 100 - kopecks) > 1e-6) throw new Error('у суммы больше двух знаков после запятой');
  return kopecks;
}

function kopecksToText_(kopecks) {
  return (kopecks / 100).toLocaleString('ru-RU', { minimumFractionDigits: 2, maximumFractionDigits: 2 });
}

/**
 * Дата из ячейки (Date или текст ГГГГ-ММ-ДД) → строка ГГГГ-ММ-ДД. Пустая ячейка — сегодня.
 * Дата в ячейке — полночь в часовом поясе таблицы, поэтому форматируется в нём же,
 * а не в поясе проекта скрипта: иначе при разных поясах уходил бы соседний день.
 */
function formatDate_(value) {
  var zone = SpreadsheetApp.getActive().getSpreadsheetTimeZone();
  if (value instanceof Date) return Utilities.formatDate(value, zone, 'yyyy-MM-dd');
  var text = String(value).trim();
  if (text === '') return Utilities.formatDate(new Date(), zone, 'yyyy-MM-dd');
  if (!/^\d{4}-\d{2}-\d{2}$/.test(text)) throw new Error('дата должна быть в формате ГГГГ-ММ-ДД');
  return text;
}
