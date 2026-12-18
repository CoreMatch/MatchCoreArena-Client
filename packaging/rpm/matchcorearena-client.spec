%global __strip /bin/true
%global debug_package %{nil}
%global source_date_epoch_from_changelog 0

Name:           matchcorearena-client
Version:        %{app_version}
Release:        %{app_release}%{?dist}
Summary:        Desktop client for MatchCore Arena matchmaking
License:        AGPL-3.0-only
URL:            https://github.com/CoreMatch/MatchCoreArena-Client
Source0:        matchcorearena-client
Source1:        matchcorearena-client.desktop
Source2:        LICENSE
Requires:       xdg-utils

%description
Desktop client for MatchCore Arena matchmaking.

%install
install -Dm0755 %{SOURCE0} %{buildroot}%{_bindir}/%{name}
install -Dm0644 %{SOURCE1} %{buildroot}%{_datadir}/applications/%{name}.desktop
install -Dm0644 %{SOURCE2} %{buildroot}%{_licensedir}/%{name}/LICENSE

%files
%license %{_licensedir}/%{name}/LICENSE
%{_bindir}/%{name}
%{_datadir}/applications/%{name}.desktop
