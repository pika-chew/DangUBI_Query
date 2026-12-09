// Multibranch Pipeline의 GitHub Branch Source가 브랜치와 PR 탐색을 담당한다.
pipeline {
    agent any

    options {
        disableConcurrentBuilds()
        timestamps()
        timeout(time: 20, unit: 'MINUTES')
        buildDiscarder(logRotator(numToKeepStr: '30'))
    }

    environment {
        REPORT_DIR = 'reports'
        CI_NETWORK = 'ci-net-mtu1450'
        GO_IMAGE = 'golang:1.25'
        GOTESTSUM_PKG = 'gotest.tools/gotestsum@v1.13.0'
        DOCKER_IMAGE = 'docker:27.3.1-cli'
        GITLEAKS_IMAGE = 'zricethezav/gitleaks:v8.21.2'
        TRIVY_IMAGE = 'aquasec/trivy:0.58.1'
    }

    stages {
        stage('Prepare') {
            steps {
                script {
                    def tag = env.BUILD_TAG.toLowerCase().replaceAll(/[^a-z0-9_.-]/, '-')
                    if (tag.length() > 120) {
                        tag = tag.substring(tag.length() - 120)
                    }
                    env.CI_IMAGE = "dangubi-query-ci:ci-${tag}"
                }
                dir(env.REPORT_DIR) {
                    deleteDir()
                }
                sh '''
                    mkdir -p "$REPORT_DIR"
                    docker network inspect "$CI_NETWORK" >/dev/null 2>&1 \
                        || docker network create --opt com.docker.network.driver.mtu=1450 "$CI_NETWORK" >/dev/null \
                        || docker network inspect "$CI_NETWORK" >/dev/null 2>&1
                '''
            }
        }

        stage('Secret Scan') {
            steps {
                script {
                    inContainer(env.GITLEAKS_IMAGE) {
                        sh 'gitleaks detect --source . --no-banner --redact --report-path "$REPORT_DIR/gitleaks.json"'
                    }
                }
            }
        }

        stage('Lint') {
            steps {
                script {
                    withGo {
                        sh '''
                            gofmt -l cmd internal > "$REPORT_DIR/gofmt.txt"
                            if [ -s "$REPORT_DIR/gofmt.txt" ]; then
                                cat "$REPORT_DIR/gofmt.txt"
                                exit 1
                            fi
                            go vet -mod=readonly ./...
                        '''
                    }
                }
            }
        }

        stage('Test') {
            steps {
                script {
                    withGo {
                        sh 'go run "$GOTESTSUM_PKG" --junitfile "$REPORT_DIR/junit.xml" -- -mod=readonly -race -count=1 ./...'
                    }
                }
            }
            post {
                always {
                    junit allowEmptyResults: true, testResults: 'reports/junit.xml'
                }
            }
        }

        stage('Build ARM64 Image') {
            steps {
                script {
                    inContainer(env.DOCKER_IMAGE, dockerSocketArgs()) {
                        sh '''
                            docker buildx build --platform linux/arm64 --provenance=false --load -t "$CI_IMAGE" .
                            platform=$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$CI_IMAGE")
                            printf '%s\n' "$platform" > "$REPORT_DIR/image-platform.txt"
                            test "$platform" = 'linux/arm64'
                        '''
                    }
                }
            }
        }

        stage('Image Scan') {
            steps {
                script {
                    inContainer(env.TRIVY_IMAGE, dockerSocketArgs()) {
                        sh '''
                            status=0
                            trivy image --image-src docker --scanners vuln --severity CRITICAL --ignore-unfixed \
                                --exit-code 1 --output "$REPORT_DIR/trivy-image.txt" "$CI_IMAGE" || status=$?
                            [ ! -f "$REPORT_DIR/trivy-image.txt" ] || cat "$REPORT_DIR/trivy-image.txt"
                            exit "$status"
                        '''
                    }
                }
            }
        }
    }

    post {
        always {
            archiveArtifacts artifacts: 'reports/**', allowEmptyArchive: true
        }
        cleanup {
            sh 'if [ -n "${CI_IMAGE:-}" ]; then docker image rm "$CI_IMAGE" >/dev/null 2>&1 || true; fi'
        }
    }
}

def withGo(Closure body) {
    inContainer(env.GO_IMAGE, '-e GOPATH=/tmp/go -e GOTOOLCHAIN=local', body)
}

def inContainer(String image, String args = '', Closure body) {
    docker.image(image).inside("--entrypoint= -e HOME=/tmp --network ${env.CI_NETWORK} ${args}") {
        body()
    }
}

def dockerSocketArgs() {
    def group = sh(script: 'stat -c %g /var/run/docker.sock', returnStdout: true).trim()
    return "-v /var/run/docker.sock:/var/run/docker.sock --group-add ${group}"
}
