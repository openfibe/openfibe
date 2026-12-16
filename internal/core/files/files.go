// Пакет files — чтение дерева и файлов проекта для просмотрщика приложения
// (add-gui 5.1): только чтение и ничего за пределами корня проекта.
package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// ErrOutside — путь ведёт за пределы проекта: сам или через символическую ссылку.
var ErrOutside = errors.New("path is outside the project")

const (
	// MaxView — сколько байт файла показывает просмотрщик; остальное отрезается с отметкой.
	MaxView = 5 << 20
	// MaxEntries — сколько строк каталога отдаётся за раз; остальные посчитаны в Omitted.
	MaxEntries = 5000
	// MaxMatches — сколько совпадений поиска отдаётся всего.
	MaxMatches = 1000
	// MaxPerFile — сколько совпадений берётся с одного файла.
	MaxPerFile = 100
	// MaxMatchText — сколько байт строки совпадения показывается.
	MaxMatchText = 300
	// binarySniff — сколько первых байт смотрится на нулевой байт, как у git.
	binarySniff = 8000
)

// Kind — вид строки дерева.
type Kind string

const (
	KindFile Kind = "file"
	KindDir  Kind = "dir"
	// KindOutside — символическая ссылка наружу проекта или в никуда: не открывается.
	KindOutside Kind = "outside"
)

// Entry — строка дерева. Ссылка внутрь проекта видна как её цель, с Target.
type Entry struct {
	Name    string
	Path    string // от корня проекта, через «/»
	Kind    Kind
	Ignored bool
	Size    int64  // у файлов
	Target  string // у символических ссылок — куда ведёт, как записано
}

// Listing — содержимое каталога: сначала каталоги, потом остальное, по имени.
type Listing struct {
	Entries []Entry
	Omitted int // сколько строк не вошло в MaxEntries
}

// Content — файл для просмотрщика.
type Content struct {
	Path      string
	Size      int64 // полный размер на диске
	Binary    bool  // текста нет
	Truncated bool  // показаны первые MaxView байт
	Text      string
	Version   string // меняется при записи файла: окно по нему перечитывает открытый файл
}

// Match — строка, где нашёлся запрос.
type Match struct {
	Path string
	Line int
	Text string
}

// Matches — итог поиска по содержимому.
type Matches struct {
	Matches   []Match
	Truncated bool // совпадений больше, чем показано
}

// List — каталог dir проекта root (dir "" — корень). Каталог .git не виден;
// игнорируемое git видно только при showIgnored и помечено.
func List(ctx context.Context, root, dir string, showIgnored bool) (Listing, error) {
	realRoot, clean, real, err := resolve(root, dir)
	if err != nil {
		return Listing{}, fmt.Errorf("list %s: %w", dir, err)
	}
	ds, err := os.ReadDir(real)
	if err != nil {
		return Listing{}, fmt.Errorf("list %s: %w", dir, err)
	}
	prefix := ""
	if clean != "." {
		prefix = filepath.ToSlash(clean) + "/"
	}
	gitDir, err := filepath.Rel(realRoot, real)
	if err != nil {
		return Listing{}, fmt.Errorf("list %s: %w", dir, err)
	}
	var out []Entry
	var gitPaths []string // пути для git относительно настоящего каталога, не через ссылку
	for _, d := range ds {
		if d.Name() == ".git" {
			continue
		}
		e, err := entry(realRoot, real, prefix, d)
		if err != nil {
			return Listing{}, fmt.Errorf("list %s: %w", dir, err)
		}
		out = append(out, e)
		gitPaths = append(gitPaths, filepath.ToSlash(filepath.Join(gitDir, d.Name())))
	}
	noGit, err := outside(ctx, realRoot)
	if err != nil {
		return Listing{}, fmt.Errorf("list %s: %w", dir, err)
	}
	var ignored []bool
	if noGit {
		ignored = noisePaths(gitPaths)
	} else {
		ignored, err = ignoredPaths(ctx, realRoot, gitDir, gitPaths)
	}
	if err != nil {
		return Listing{}, fmt.Errorf("list %s: %w", dir, err)
	}
	kept := out[:0]
	for i, e := range out {
		e.Ignored = ignored[i]
		if e.Ignored && !showIgnored {
			continue
		}
		kept = append(kept, e)
	}
	slices.SortFunc(kept, func(a, b Entry) int {
		if (a.Kind == KindDir) != (b.Kind == KindDir) {
			if a.Kind == KindDir {
				return -1
			}
			return 1
		}
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	l := Listing{Entries: kept}
	if len(kept) > MaxEntries {
		l.Entries, l.Omitted = kept[:MaxEntries], len(kept)-MaxEntries
	}
	return l, nil
}

// entry — строка дерева для d в каталоге real; ссылка проверяется на выход наружу.
func entry(realRoot, real, prefix string, d fs.DirEntry) (Entry, error) {
	e := Entry{Name: d.Name(), Path: prefix + d.Name(), Kind: KindFile}
	info, err := d.Info()
	if err != nil {
		return e, err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		if info.IsDir() {
			e.Kind = KindDir
		} else {
			e.Size = info.Size()
		}
		return e, nil
	}
	p := filepath.Join(real, d.Name())
	if e.Target, err = os.Readlink(p); err != nil {
		return e, err
	}
	target, err := filepath.EvalSymlinks(p)
	if err != nil || !within(realRoot, target) {
		e.Kind = KindOutside
		return e, nil
	}
	ti, err := os.Stat(target)
	if err != nil {
		e.Kind = KindOutside
		return e, nil
	}
	if ti.IsDir() {
		e.Kind = KindDir
	} else {
		e.Size = ti.Size()
	}
	return e, nil
}

// ignoredPaths — какие из paths игнорирует git (отслеживаемые не игнорируются).
// Внутри игнорируемого каталога dir игнорируемо всё.
func ignoredPaths(ctx context.Context, realRoot, dir string, paths []string) ([]bool, error) {
	out := make([]bool, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	ask := paths
	if dir != "." {
		ask = append([]string{filepath.ToSlash(dir)}, paths...)
	}
	var stdin bytes.Buffer
	for _, p := range ask {
		stdin.WriteString(p)
		stdin.WriteByte(0)
	}
	res, err := gitx.Run(ctx, realRoot, nil, stdin.Bytes(), "check-ignore", "-z", "--stdin")
	if err != nil && res.ExitCode != 1 {
		if msg := strings.TrimSpace(string(res.Stderr)); msg != "" {
			return nil, fmt.Errorf("check ignored files: %s", msg)
		}
		return nil, fmt.Errorf("check ignored files: %w", err)
	}
	hit := map[string]bool{}
	for p := range strings.SplitSeq(string(res.Stdout), "\x00") {
		if p != "" {
			hit[p] = true
		}
	}
	all := dir != "." && hit[filepath.ToSlash(dir)]
	for i, p := range paths {
		out[i] = all || hit[p]
	}
	return out, nil
}

// Read — файл rel проекта root: текст до MaxView байт или отметка «двоичный».
func Read(ctx context.Context, root, rel string) (Content, error) {
	_, clean, real, err := resolve(root, rel)
	if err != nil {
		return Content{}, fmt.Errorf("read %s: %w", rel, err)
	}
	// Вид — до открытия: открытие именованного канала ждёт пишущего вечно.
	if info, err := os.Stat(real); err != nil {
		return Content{}, fmt.Errorf("read %s: %w", rel, err)
	} else if !info.Mode().IsRegular() {
		return Content{}, fmt.Errorf("read %s: not a regular file", rel)
	}
	f, err := os.Open(real)
	if err != nil {
		return Content{}, fmt.Errorf("read %s: %w", rel, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Content{}, fmt.Errorf("read %s: %w", rel, err)
	}
	buf, err := io.ReadAll(io.LimitReader(f, MaxView+1))
	if err != nil {
		return Content{}, fmt.Errorf("read %s: %w", rel, err)
	}
	c := Content{Path: filepath.ToSlash(clean), Size: max(info.Size(), int64(len(buf))), Version: version(info)}
	if bytes.IndexByte(buf[:min(len(buf), binarySniff)], 0) >= 0 {
		c.Binary = true
		return c, nil
	}
	if len(buf) > MaxView {
		c.Truncated = true
		buf = cutRunes(buf[:MaxView])
	}
	c.Text = string(buf)
	return c, nil
}

// cutRunes срезает с конца до трёх байт недописанной буквы UTF-8.
func cutRunes(b []byte) []byte {
	for range utf8.UTFMax - 1 {
		if r, _ := utf8.DecodeLastRune(b); r != utf8.RuneError || len(b) == 0 {
			break
		}
		b = b[:len(b)-1]
	}
	return b
}

// Version — версия файла rel: размер и время изменения. Окно опрашивает её у открытого файла.
func Version(root, rel string) (string, error) {
	_, _, real, err := resolve(root, rel)
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", rel, err)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", fmt.Errorf("stat %s: %w", rel, err)
	}
	return version(info), nil
}

func version(info fs.FileInfo) string {
	return strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

// Grep ищет строку query (как есть, не выражение) в отслеживаемых и новых файлах
// проекта, без игнорируемых и двоичных. Порядок — по пути и строке.
func Grep(ctx context.Context, root, query string, caseSensitive bool) (Matches, error) {
	if strings.TrimSpace(query) == "" {
		return Matches{}, nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Matches{}, fmt.Errorf("search: %w", err)
	}
	noGit, err := outside(ctx, realRoot)
	if err != nil {
		return Matches{}, fmt.Errorf("search: %w", err)
	}
	if noGit {
		return grepWalk(ctx, realRoot, query, caseSensitive)
	}
	// Настройки пользователя не меняют вид вывода: пути от каталога, без колонок и цвета;
	// с -z git пути не кавычит.
	args := []string{"-c", "grep.fullName=false", "-c", "grep.column=false",
		"grep", "-z", "-n", "-I", "--untracked", "--no-color", "-F", "-m", strconv.Itoa(MaxPerFile)}
	if !caseSensitive {
		args = append(args, "-i")
	}
	args = append(args, "-e", query, "--")
	res, err := gitx.Run(ctx, realRoot, nil, nil, args...)
	if err != nil && res.ExitCode != 1 {
		if msg := strings.TrimSpace(string(res.Stderr)); msg != "" {
			return Matches{}, fmt.Errorf("search: %s", msg)
		}
		return Matches{}, fmt.Errorf("search: %w", err)
	}
	var out Matches
	perFile := map[string]int{}
	rest := res.Stdout
	for len(rest) > 0 {
		// Строка вывода: путь\0номер\0текст\n.
		path, after, ok := bytes.Cut(rest, []byte{0})
		if !ok {
			break
		}
		num, after, ok := bytes.Cut(after, []byte{0})
		if !ok {
			break
		}
		text, after, _ := bytes.Cut(after, []byte{'\n'})
		rest = after
		n, err := strconv.Atoi(string(num))
		if err != nil {
			return Matches{}, fmt.Errorf("search: bad line number %q", num)
		}
		m := Match{Path: string(path), Line: n, Text: string(text)}
		if len(m.Text) > MaxMatchText {
			m.Text = string(cutRunes([]byte(m.Text[:MaxMatchText]))) + "…"
		}
		if perFile[m.Path]++; perFile[m.Path] == MaxPerFile {
			out.Truncated = true
		}
		out.Matches = append(out.Matches, m)
	}
	slices.SortStableFunc(out.Matches, func(a, b Match) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	if len(out.Matches) > MaxMatches {
		out.Matches, out.Truncated = out.Matches[:MaxMatches], true
	}
	return out, nil
}

// MaxImage — предел картинки, которую документ показывает из проекта.
const MaxImage = 10 << 20

// imageTypes — картинки, которые показывает документ, по расширению.
var imageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".svg": "image/svg+xml", ".bmp": "image/bmp", ".ico": "image/x-icon", ".avif": "image/avif",
}

// ImageData — картинка проекта для документа.
type ImageData struct {
	Mime string
	Data []byte
}

// Image — картинка rel проекта root для отрисованного Markdown.
func Image(root, rel string) (ImageData, error) {
	mime, ok := imageTypes[strings.ToLower(filepath.Ext(rel))]
	if !ok {
		return ImageData{}, fmt.Errorf("image %s: not an image", rel)
	}
	_, _, real, err := resolve(root, rel)
	if err != nil {
		return ImageData{}, fmt.Errorf("image %s: %w", rel, err)
	}
	info, err := os.Stat(real)
	if err != nil {
		return ImageData{}, fmt.Errorf("image %s: %w", rel, err)
	}
	if !info.Mode().IsRegular() {
		return ImageData{}, fmt.Errorf("image %s: not a regular file", rel)
	}
	if info.Size() > MaxImage {
		return ImageData{}, fmt.Errorf("image %s: larger than %d MiB", rel, MaxImage>>20)
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return ImageData{}, fmt.Errorf("image %s: %w", rel, err)
	}
	return ImageData{Mime: mime, Data: data}, nil
}

// Path — настоящий путь файла или каталога rel внутри root (для внешнего редактора);
// путь наружу — ErrOutside.
func Path(root, rel string) (string, error) {
	_, _, real, err := resolve(root, rel)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", rel, err)
	}
	return real, nil
}

// resolve — настоящий путь rel внутри root. Абсолютный путь, «..» наружу и ссылка
// наружу — ErrOutside; битая ссылка тоже: её цели в проекте нет.
func resolve(root, rel string) (realRoot, clean, real string, err error) {
	if filepath.IsAbs(rel) || strings.ContainsRune(rel, 0) {
		return "", "", "", ErrOutside
	}
	clean = filepath.Clean(filepath.FromSlash(rel))
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", "", "", ErrOutside
	}
	if realRoot, err = filepath.EvalSymlinks(root); err != nil {
		return "", "", "", err
	}
	// Каждая ступень пути — внутри проекта: путь через ссылку наружу закрыт,
	// даже если дальше он возвращается в проект.
	real, p := realRoot, realRoot
	if clean == "." {
		return realRoot, clean, real, nil
	}
	for part := range strings.SplitSeq(clean, string(filepath.Separator)) {
		p = filepath.Join(p, part)
		if real, err = filepath.EvalSymlinks(p); err != nil {
			if info, lerr := os.Lstat(p); lerr == nil && info.Mode()&fs.ModeSymlink != 0 {
				return "", "", "", ErrOutside
			}
			return "", "", "", err
		}
		if !within(realRoot, real) {
			return "", "", "", ErrOutside
		}
	}
	return realRoot, clean, real, nil
}

// within — путь p внутри каталога dir или равен ему (оба настоящие).
func within(dir, p string) bool {
	r, err := filepath.Rel(dir, p)
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) && !filepath.IsAbs(r)
}
