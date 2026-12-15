# rpmbuild -ba packaging/lr-bbs.spec
# 前端产物需先构建：cd web && npm ci && npm run build
Name:           lr-bbs
Version:        0.1.0
Release:        1%{?dist}
Summary:        论坛 / 博客 / Wiki 三合一站点
License:        MIT
URL:            https://github.com/oklinux/lr-bbs
Source0:        %{name}-%{version}.tar.gz
Source1:        lr-bbs.service
Source2:        lr-bbs.conf
Source3:        lr-bbs.8
BuildRequires:  golang >= 1.22
Requires:       systemd
Requires(pre):  shadow-utils
%{?systemd_requires}
BuildArch:      x86_64

%description
Go 单二进制，SQLite 单文件库，前端 Vue 3 静态产物。
静态文件、gzip、缓存头、HTTPS 跳转都在进程里，不需要 nginx。

%prep
%setup -q

%build
export CGO_ENABLED=0
go build -buildvcs=false -trimpath -ldflags="-s -w" -o bin/lr-bbs ./cmd/lr-bbs

%install
rm -rf %{buildroot}
install -Dm755 bin/lr-bbs %{buildroot}%{_sbindir}/lr-bbs
mkdir -p %{buildroot}%{_datadir}/lr-bbs
cp -a web/dist %{buildroot}%{_datadir}/lr-bbs/dist
install -Dm644 %{SOURCE1} %{buildroot}%{_unitdir}/lr-bbs.service
install -Dm644 %{SOURCE2} %{buildroot}%{_sysconfdir}/lr-bbs/lr-bbs.conf
install -Dm644 %{SOURCE3} %{buildroot}%{_mandir}/man8/lr-bbs.8
mkdir -p %{buildroot}%{_localstatedir}/lib/lr-bbs
mkdir -p %{buildroot}/home/lr-bbs/data
mkdir -p %{buildroot}%{_localstatedir}/backups/lr-bbs

%pre
getent group lr-bbs >/dev/null || groupadd -r lr-bbs
getent passwd lr-bbs >/dev/null || useradd -r -g lr-bbs -d /home/lr-bbs -s /sbin/nologin -c "lr-bbs" lr-bbs
exit 0

%post
%systemd_post lr-bbs.service
install -d -o lr-bbs -g lr-bbs -m 0750 /var/lib/lr-bbs /home/lr-bbs /home/lr-bbs/data /var/backups/lr-bbs
chown -R lr-bbs:lr-bbs /var/lib/lr-bbs /home/lr-bbs /var/backups/lr-bbs 2>/dev/null || true

%preun
%systemd_preun lr-bbs.service

%postun
%systemd_postun_with_restart lr-bbs.service

%files
%{_sbindir}/lr-bbs
%{_datadir}/lr-bbs
%config(noreplace) %{_sysconfdir}/lr-bbs/lr-bbs.conf
%{_unitdir}/lr-bbs.service
%{_mandir}/man8/lr-bbs.8*
%dir %attr(0750,lr-bbs,lr-bbs) %{_localstatedir}/lib/lr-bbs
%dir %attr(0750,lr-bbs,lr-bbs) /home/lr-bbs
%dir %attr(0750,lr-bbs,lr-bbs) /home/lr-bbs/data
%dir %attr(0750,lr-bbs,lr-bbs) %{_localstatedir}/backups/lr-bbs
