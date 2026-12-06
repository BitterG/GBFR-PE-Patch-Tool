@echo off
setlocal

echo [1/5] Building patch_core.dll (auto chat / monster hooks)...
cd /d "%~dp0" || exit /b %errorlevel%
call build_dll.bat
if errorlevel 1 exit /b %errorlevel%

echo [2/5] Generating Wails bindings...
cd /d "%~dp0" || exit /b %errorlevel%
if not exist "go.sum" (
	echo Generating go.sum...
	call go mod tidy
	if errorlevel 1 exit /b %errorlevel%
)
dir /b /a-d "frontend\dist" >nul 2>nul
if errorlevel 1 (
	if not exist "frontend\dist" mkdir "frontend\dist"
	type nul > "frontend\dist\index.html"
)
wails generate module
if errorlevel 1 exit /b %errorlevel%

echo [3/5] Building frontend...
cd /d "%~dp0frontend" || exit /b %errorlevel%
if not exist "node_modules\pinyin-pro\package.json" (
	echo Installing frontend dependencies...
	call npm install
	if errorlevel 1 exit /b %errorlevel%
)
where bun >nul 2>nul
if %errorlevel%==0 (
	echo Using bun for frontend build...
	call bun run build
) else (
	call npm run build
)
if errorlevel 1 exit /b %errorlevel%

echo [4/5] Compressing embedded payloads...
cd /d "%~dp0" || exit /b %errorlevel%
go run ./cmd/embedpack
if errorlevel 1 exit /b %errorlevel%

echo [5/5] Building Wails app...
cd /d "%~dp0" || exit /b %errorlevel%
wails build -s -skipembedcreate -trimpath -tags compress_embeds
if errorlevel 1 exit /b %errorlevel%

echo Build complete.
exit /b 0
