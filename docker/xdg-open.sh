#!/bin/sh
# 앱이 여는 웹 주소는 원격 Chrome의 새 탭으로, Chrome이 여는 claude: 주소는 앱으로 보낸다.
exec /usr/local/bin/remote-browser open "$1"
