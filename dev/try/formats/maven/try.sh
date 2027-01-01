#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
: "${PKG_URL:?}" "${PKG_TOKEN:?}" "${COUNT:?}" "${VERSIONS:?}" "${PUBLIC:?}" "${TRY_OUT:?}" "${TRY_CACHE:?}"
command -v mvn >/dev/null || { echo "mvn is not installed" >&2; exit 1; }
command -v java >/dev/null || { echo "java is not installed" >&2; exit 1; }

hosted="${TRY_MAVEN_HOSTED:-maven-releases}"
group="${TRY_MAVEN_GROUP:-maven-public}"
group_id=com.example.try
group_path=com/example/try
export PKG_TOKEN PKG_MAVEN_URL="$PKG_URL/repository/$group/"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

mvn_run() {
  local repo="$1"
  shift
  mvn -B -q -s "$here/settings.xml" -Dmaven.repo.local="$repo" "$@"
}

artifact() { printf 'try-lib-%03d' "$1"; }
class_name() { printf 'Lib%03d' "$1"; }
package_name() { printf 'com.example.trylib.l%03d' "$1"; }

exists() {
  local a="$1" v="$2" code
  code="$(curl -sS --max-time 30 -o /dev/null -w '%{http_code}' -u "token:$PKG_TOKEN" "$PKG_URL/repository/$hosted/$group_path/$a/$v/$a-$v.pom")"
  case "$code" in
    200) return 0 ;;
    404) return 1 ;;
    *) echo "checking $a:$v: status $code" >&2; exit 1 ;;
  esac
}

write_module() {
  local i="$1" v="$2" dir="$3" a pkg cls
  a="$(artifact "$i")"
  pkg="$(package_name "$i")"
  cls="$(class_name "$i")"
  mkdir -p "$dir/src/main/java/${pkg//.//}"
  cat >"$dir/pom.xml" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>$group_id</groupId>
  <artifactId>$a</artifactId>
  <version>$v</version>
  <packaging>jar</packaging>
  <description>Sample package uploaded by make try</description>
  <properties>
    <maven.compiler.release>17</maven.compiler.release>
    <project.build.sourceEncoding>UTF-8</project.build.sourceEncoding>
  </properties>
  <distributionManagement>
    <repository>
      <id>packhouse</id>
      <url>$PKG_URL/repository/$hosted/</url>
    </repository>
  </distributionManagement>
  <build>
    <plugins>
      <plugin>
        <groupId>org.apache.maven.plugins</groupId>
        <artifactId>maven-source-plugin</artifactId>
        <version>3.3.1</version>
        <executions>
          <execution>
            <id>attach-sources</id>
            <goals><goal>jar-no-fork</goal></goals>
          </execution>
        </executions>
      </plugin>
    </plugins>
  </build>
</project>
EOF
  cat >"$dir/src/main/java/${pkg//.//}/$cls.java" <<EOF
package $pkg;

public final class $cls {
    private $cls() {
    }

    public static String hello() {
        return "$group_id:$a:$v";
    }
}
EOF
}

echo "-- checking $((COUNT * VERSIONS)) package version(s) in $hosted"
uploaded=0
skipped=0
for ((j = 0; j < VERSIONS; j++)); do
  v="1.0.$j"
  reactor="$work/publish-$v"
  modules=()
  for ((i = 1; i <= COUNT; i++)); do
    a="$(artifact "$i")"
    if exists "$a" "$v"; then
      skipped=$((skipped + 1))
      continue
    fi
    write_module "$i" "$v" "$reactor/$a"
    modules+=("$a")
  done
  [ "${#modules[@]}" -eq 0 ] && continue
  echo "-- deploying ${#modules[@]} package(s) at version $v to $hosted"
  {
    cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>$group_id</groupId>
  <artifactId>try-reactor</artifactId>
  <version>$v</version>
  <packaging>pom</packaging>
  <properties>
    <maven.deploy.skip>true</maven.deploy.skip>
    <maven.install.skip>true</maven.install.skip>
  </properties>
  <modules>
EOF
    printf '    <module>%s</module>\n' "${modules[@]}"
    printf '  </modules>\n</project>\n'
  } >"$reactor/pom.xml"
  (cd "$reactor" && mvn_run "$TRY_CACHE/m2" deploy)
  uploaded=$((uploaded + ${#modules[@]}))
done

latest="1.0.$((VERSIONS - 1))"
app="$work/app"
main_dir="$app/src/main/java/com/example/tryapp"
mkdir -p "$main_dir"
{
  cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>com.example.tryapp</groupId>
  <artifactId>try-app</artifactId>
  <version>1.0.0</version>
  <properties>
    <maven.compiler.release>17</maven.compiler.release>
    <project.build.sourceEncoding>UTF-8</project.build.sourceEncoding>
  </properties>
  <dependencies>
EOF
  for ((i = 1; i <= COUNT; i++)); do
    printf '    <dependency><groupId>%s</groupId><artifactId>%s</artifactId><version>%s</version></dependency>\n' \
      "$group_id" "$(artifact "$i")" "$latest"
  done
  if [ "$PUBLIC" = 1 ]; then
    printf '    <dependency><groupId>org.apache.commons</groupId><artifactId>commons-lang3</artifactId><version>3.17.0</version></dependency>\n'
  fi
  printf '  </dependencies>\n</project>\n'
} >"$app/pom.xml"
{
  printf 'package com.example.tryapp;\n\npublic final class Main {\n    public static void main(String[] args) {\n'
  for ((i = 1; i <= COUNT; i++)); do
    printf '        System.out.println(%s.%s.hello());\n' "$(package_name "$i")" "$(class_name "$i")"
  done
  if [ "$PUBLIC" = 1 ]; then
    printf '        System.out.println(org.apache.commons.lang3.StringUtils.capitalize("public dependency resolved"));\n'
  fi
  printf '    }\n}\n'
} >"$main_dir/Main.java"

echo "-- building an application that depends on $COUNT package(s) at $latest through $group with an empty local repository"
echo "-- Maven plugins$([ "$PUBLIC" = 1 ] && echo " and commons-lang3") come through the maven-central proxy; the first run is slow or times out when its upstream is unreachable (point maven-central at a reachable mirror)"
app_repo="$work/app-m2"
(cd "$app" && mvn_run "$app_repo" compile dependency:build-classpath -Dmdep.outputFile=classpath.txt)
output="$(java -cp "$app/target/classes:$(cat "$app/classpath.txt")" com.example.tryapp.Main)"
internal_lines="$(grep -c "^$group_id:try-lib-[0-9]*:$latest\$" <<<"$output" || true)"
app_status=ok
if [ "$internal_lines" -ne "$COUNT" ]; then
  echo "application printed $internal_lines of $COUNT package greetings" >&2
  app_status=failed
fi
if [ "$PUBLIC" = 1 ] && ! grep -q '^Public dependency resolved$' <<<"$output"; then
  echo "application did not use the public dependency" >&2
  app_status=failed
fi
downloaded="$(find "$app_repo" -type f \( -name '*.jar' -o -name '*.pom' \) | wc -l | tr -d ' ')"
echo "-- application ran: $internal_lines internal package(s), $downloaded artifact file(s) downloaded"

echo "$COUNT $uploaded $skipped $downloaded $app_status" >"$TRY_OUT"
[ "$app_status" = ok ]
