#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
: "${PKG_URL:?}" "${PKG_TOKEN:?}" "${COUNT:?}" "${PUBLIC:?}" "${TRY_OUT:?}" "${TRY_CACHE:?}" "${TRY_LIB:?}"
# shellcheck source=dev/try/lib/readme.sh
. "$TRY_LIB/readme.sh"
command -v mvn >/dev/null || { echo "mvn is not installed" >&2; exit 1; }
command -v java >/dev/null || { echo "java is not installed" >&2; exit 1; }

hosted="${TRY_MAVEN_HOSTED:-maven-releases}"
group="${TRY_MAVEN_GROUP:-maven-public}"
group_id=com.example.try
group_path=com/example/try
versions_plugin=org.codehaus.mojo:versions-maven-plugin:2.18.0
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
next_patch() { awk -F. '{ printf "%d.%d.%d\n", $1, $2, $3 + 1 }' <<<"$1"; }

latest_version() {
  local a="$1" code
  code="$(curl -sS --max-time 30 -o "$work/metadata.xml" -w '%{http_code}' -u "token:$PKG_TOKEN" "$PKG_URL/repository/$hosted/$group_path/$a/maven-metadata.xml")"
  case "$code" in
    200) sed -n 's#.*<version>\([0-9][0-9.]*\)</version>.*#\1#p' "$work/metadata.xml" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1 ;;
    404) ;;
    *) echo "reading $a metadata: status $code" >&2; exit 1 ;;
  esac
}

public_dependency() {
  [ "$PUBLIC" = 1 ] || return 0
  cat <<EOF
  <dependencies>
    <dependency>
      <groupId>org.apache.commons</groupId>
      <artifactId>commons-lang3</artifactId>
      <version>3.17.0</version>
      <optional>true</optional>
    </dependency>
  </dependencies>
EOF
}

write_module() {
  local i="$1" v="$2" dir="$3" a pkg cls
  a="$(artifact "$i")"
  pkg="$(package_name "$i")"
  cls="$(class_name "$i")"
  mkdir -p "$dir/src/main/java/${pkg//.//}" "$dir/src/main/resources/META-INF"
  try_readme "$dir/src/main/resources/META-INF/README.md" "$group_id:$a" "$v" xml \
    "<dependency><groupId>$group_id</groupId><artifactId>$a</artifactId><version>$v</version></dependency>"
  cat >"$dir/pom.xml" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>$group_id</groupId>
  <artifactId>$a</artifactId>
  <version>$v</version>
  <packaging>jar</packaging>
  <name>$a</name>
  <description>$(try_description "$group_id:$a" "$v")</description>
  <url>https://example.com/packhouse-try/$a</url>
  <licenses>
    <license>
      <name>MIT</name>
      <url>https://opensource.org/license/mit</url>
    </license>
  </licenses>
  <developers>
    <developer>
      <id>make-try</id>
      <name>Packhouse make try</name>
    </developer>
  </developers>
  <scm>
    <url>https://github.com/example/packhouse-try</url>
    <connection>scm:git:https://github.com/example/packhouse-try.git</connection>
  </scm>
$(public_dependency)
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

deploy() {
  local label="$1" reactor="$2"
  shift 2
  local modules=("$@")
  [ "${#modules[@]}" -eq 0 ] && return 0
  echo "-- deploying ${#modules[@]} $label to $hosted"
  {
    cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0">
  <modelVersion>4.0.0</modelVersion>
  <groupId>$group_id</groupId>
  <artifactId>try-reactor</artifactId>
  <version>0</version>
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
}

echo "-- checking $COUNT package(s) in $hosted"
current=()
published=0
skipped=0
base=()
for ((i = 1; i <= COUNT; i++)); do
  a="$(artifact "$i")"
  v="$(latest_version "$a")"
  if [ -n "$v" ]; then
    skipped=$((skipped + 1))
  else
    v=1.0.0
    write_module "$i" "$v" "$work/base/$a"
    base+=("$a")
  fi
  current[i]="$v"
done
deploy "new package(s) at 1.0.0" "$work/base" "${base[@]}"
published=$((published + ${#base[@]}))
echo "-- published $published new package(s) at 1.0.0, $skipped already existed"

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
    printf '    <dependency>\n      <groupId>%s</groupId>\n      <artifactId>%s</artifactId>\n      <version>%s</version>\n    </dependency>\n' \
      "$group_id" "$(artifact "$i")" "${current[i]}"
  done
  if [ "$PUBLIC" = 1 ]; then
    printf '    <dependency>\n      <groupId>org.apache.commons</groupId>\n      <artifactId>commons-lang3</artifactId>\n      <version>3.17.0</version>\n    </dependency>\n'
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

app_repo="$work/app-m2"
app_status=ok

run_app() {
  local phase="$1" ok=0 i line output
  shift
  local expected=("$@")
  rm -rf "$app/target"
  (cd "$app" && mvn_run "$app_repo" compile dependency:build-classpath -Dmdep.outputFile=classpath.txt)
  output="$(java -cp "$app/target/classes:$(cat "$app/classpath.txt")" com.example.tryapp.Main)"
  for ((i = 1; i <= COUNT; i++)); do
    line="$group_id:$(artifact "$i"):${expected[i - 1]}"
    if grep -qx "$line" <<<"$output"; then
      ok=$((ok + 1))
    else
      echo "application did not print $line after it was $phase" >&2
      app_status=failed
    fi
  done
  if [ "$PUBLIC" = 1 ] && ! grep -q '^Public dependency resolved$' <<<"$output"; then
    echo "application did not use the public dependency" >&2
    app_status=failed
  fi
  echo "-- application ran after it was $phase: $ok of $COUNT package(s) at the expected version"
}

echo "-- building an application pinned to the current versions through $group with an empty local repository"
echo "-- Maven plugins$([ "$PUBLIC" = 1 ] && echo " and commons-lang3") come through the maven-central proxy; the first run is slow or times out when its upstream is unreachable (point maven-central at a reachable mirror)"
run_app installed "${current[@]}"

target=()
next=()
for ((i = 1; i <= COUNT; i++)); do
  a="$(artifact "$i")"
  target[i]="$(next_patch "${current[i]}")"
  write_module "$i" "${target[i]}" "$work/next/$a"
  next+=("$a")
done
deploy "new version(s)" "$work/next" "${next[@]}"
published=$((published + ${#next[@]}))

echo "-- upgrading the application with mvn versions:use-latest-releases"
(cd "$app" && mvn_run "$app_repo" -U "$versions_plugin:use-latest-releases" -Dincludes="$group_id:*" -DgenerateBackupPoms=false)
for ((i = 1; i <= COUNT; i++)); do
  echo "   $(artifact "$i") ${current[i]} -> ${target[i]}"
done
run_app upgraded "${target[@]}"

downloaded="$(find "$app_repo" -type f \( -name '*.jar' -o -name '*.pom' \) | wc -l | tr -d ' ')"
echo "$COUNT $published $skipped ${current[1]}->${target[1]} $downloaded $app_status" >"$TRY_OUT"
[ "$app_status" = ok ]
