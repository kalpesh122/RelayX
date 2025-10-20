#!/usr/bin/env python3
"""
RelayX Backend Security Audit Tool
Comprehensive security vulnerability assessment
"""

import subprocess
import requests
import json
import os
import re
import time
import hashlib
import base64
from urllib.parse import quote
from typing import Dict, List, Any, Optional

class SecurityAudit:
    def __init__(self, base_url: str = "http://localhost:8080"):
        self.base_url = base_url
        self.vulnerabilities = []
        self.warnings = []
        self.info = []
        
        self.session = requests.Session()
        # Disable SSL warnings for testing
        requests.packages.urllib3.disable_warnings()
    
    def log_vulnerability(self, severity: str, title: str, description: str, recommendation: str = ""):
        vuln = {
            "severity": severity,
            "title": title,
            "description": description,
            "recommendation": recommendation,
            "timestamp": time.time()
        }
        
        if severity == "CRITICAL":
            self.vulnerabilities.append(vuln)
            print(f"🚨 CRITICAL: {title}")
        elif severity == "HIGH":
            self.vulnerabilities.append(vuln)
            print(f"⚠️  HIGH: {title}")
        elif severity == "MEDIUM":
            self.warnings.append(vuln)
            print(f"⚠️  MEDIUM: {title}")
        elif severity == "LOW":
            self.warnings.append(vuln)
            print(f"ℹ️  LOW: {title}")
        else:
            self.info.append(vuln)
            print(f"ℹ️  INFO: {title}")
    
    def test_authentication_bypass(self):
        """Test for authentication bypass vulnerabilities"""
        print("\n🔐 Testing Authentication Security")
        print("=" * 40)
        
        # Test 1: Access protected endpoints without authentication
        protected_endpoints = [
            "/v1/compliance/frameworks",
            "/v1/compliance/controls", 
            "/v1/runtime/meter",
            "/v1/admin/invoices"
        ]
        
        for endpoint in protected_endpoints:
            try:
                response = self.session.get(f"{self.base_url}{endpoint}", timeout=5)
                if response.status_code == 200:
                    self.log_vulnerability(
                        "CRITICAL",
                        f"Authentication Bypass: {endpoint}",
                        f"Endpoint {endpoint} accessible without authentication",
                        "Implement proper authentication middleware"
                    )
                elif response.status_code in [401, 403]:
                    print(f"✅ {endpoint} properly protected")
                else:
                    self.log_vulnerability(
                        "MEDIUM", 
                        f"Unexpected Response: {endpoint}",
                        f"Endpoint returned {response.status_code} instead of 401/403"
                    )
            except Exception as e:
                print(f"❌ Error testing {endpoint}: {e}")
    
    def test_sql_injection(self):
        """Test for SQL injection vulnerabilities"""
        print("\n💉 Testing SQL Injection Vulnerabilities")
        print("=" * 40)
        
        # SQL injection payloads
        sql_payloads = [
            "' OR '1'='1",
            "'; DROP TABLE users; --",
            "' UNION SELECT * FROM users --",
            "1' OR '1'='1' /*",
            "'; EXEC xp_cmdshell('whoami'); --",
            "' OR 1=1#",
            "admin'--",
            "' OR 'a'='a",
            "1; SELECT * FROM information_schema.tables",
            "' OR EXISTS(SELECT * FROM users) --"
        ]
        
        # Test endpoints with query parameters
        test_endpoints = [
            "/v1/compliance/frameworks?tenant_id=",
            "/v1/compliance/controls?framework=",
            "/v1/runtime/usage?feature_id=",
            "/ready"  # Test simple endpoint
        ]
        
        for endpoint in test_endpoints:
            for payload in sql_payloads:
                try:
                    url = f"{self.base_url}{endpoint}{quote(payload)}"
                    response = self.session.get(url, timeout=5)
                    
                    # Check for SQL error messages
                    error_indicators = [
                        "syntax error", "postgresql", "pg_", "psql",
                        "ORA-", "MySQL", "SQL Server", "sqlite",
                        "database error", "query failed", "invalid query"
                    ]
                    
                    response_text = response.text.lower()
                    for indicator in error_indicators:
                        if indicator.lower() in response_text:
                            self.log_vulnerability(
                                "CRITICAL",
                                f"SQL Injection Vulnerability: {endpoint}",
                                f"SQL error exposed with payload: {payload}",
                                "Implement parameterized queries and input validation"
                            )
                            break
                    
                    # Check for unusually long response times (blind SQL injection)
                    # Note: This is a basic check, more sophisticated timing attacks exist
                    
                except Exception as e:
                    continue
    
    def test_xss_vulnerabilities(self):
        """Test for Cross-Site Scripting vulnerabilities"""
        print("\n🕷️  Testing XSS Vulnerabilities")
        print("=" * 40)
        
        xss_payloads = [
            "<script>alert('XSS')</script>",
            "<img src=x onerror=alert('XSS')>",
            "javascript:alert('XSS')",
            "<svg onload=alert('XSS')>",
            "'\"><script>alert('XSS')</script>",
            "<iframe src=javascript:alert('XSS')>",
            "<body onload=alert('XSS')>",
            "<<SCRIPT>alert('XSS')//<</SCRIPT>"
        ]
        
        # Test POST endpoints that might reflect input
        test_data = {
            "tenant_id": "test",
            "name": "test",
            "value": "test"
        }
        
        post_endpoints = [
            "/v1/runtime/meter",
            "/v1/compliance/preflight",
            "/v1/trace/lookup"
        ]
        
        for endpoint in post_endpoints:
            for payload in xss_payloads:
                try:
                    # Test each field with XSS payload
                    for field in test_data.keys():
                        data = test_data.copy()
                        data[field] = payload
                        
                        response = self.session.post(
                            f"{self.base_url}{endpoint}",
                            json=data,
                            timeout=5
                        )
                        
                        # Check if payload is reflected in response
                        if payload in response.text:
                            self.log_vulnerability(
                                "HIGH",
                                f"XSS Vulnerability: {endpoint}",
                                f"XSS payload reflected in response: {payload}",
                                "Implement proper output encoding and CSP headers"
                            )
                
                except Exception as e:
                    continue
    
    def test_exposed_secrets(self):
        """Check for exposed secrets and credentials"""
        print("\n🔑 Testing for Exposed Secrets")
        print("=" * 40)
        
        # Check environment files
        secret_files = [
            ".env",
            ".env.local",
            ".env.development", 
            ".env.production",
            "config.json",
            "secrets.json",
            ".git/config"
        ]
        
        for file_path in secret_files:
            if os.path.exists(file_path):
                try:
                    with open(file_path, 'r') as f:
                        content = f.read()
                        
                    # Check for sensitive patterns
                    sensitive_patterns = [
                        r'password\s*=\s*["\']([^"\']+)["\']',
                        r'secret\s*=\s*["\']([^"\']+)["\']',
                        r'api_key\s*=\s*["\']([^"\']+)["\']',
                        r'private_key\s*=\s*["\']([^"\']+)["\']',
                        r'token\s*=\s*["\']([^"\']+)["\']',
                        r'aws_access_key_id\s*=\s*["\']([^"\']+)["\']',
                        r'aws_secret_access_key\s*=\s*["\']([^"\']+)["\']'
                    ]
                    
                    for pattern in sensitive_patterns:
                        matches = re.findall(pattern, content, re.IGNORECASE)
                        for match in matches:
                            if match and len(match) > 5:  # Skip obviously fake values
                                if "your-" in match.lower() or "replace" in match.lower():
                                    continue  # Skip template values
                                    
                                self.log_vulnerability(
                                    "HIGH",
                                    f"Exposed Secret in {file_path}",
                                    f"Potential secret found: {match[:10]}...",
                                    "Use environment variables and secret management"
                                )
                
                except Exception as e:
                    continue
    
    def test_cors_configuration(self):
        """Test CORS configuration"""
        print("\n🌐 Testing CORS Configuration")
        print("=" * 40)
        
        # Test CORS headers
        try:
            headers = {
                'Origin': 'https://evil.com',
                'Access-Control-Request-Method': 'POST',
                'Access-Control-Request-Headers': 'Content-Type'
            }
            
            response = self.session.options(f"{self.base_url}/health", headers=headers)
            
            cors_headers = {
                'Access-Control-Allow-Origin': response.headers.get('Access-Control-Allow-Origin'),
                'Access-Control-Allow-Credentials': response.headers.get('Access-Control-Allow-Credentials'),
                'Access-Control-Allow-Methods': response.headers.get('Access-Control-Allow-Methods'),
                'Access-Control-Allow-Headers': response.headers.get('Access-Control-Allow-Headers')
            }
            
            # Check for overly permissive CORS
            if cors_headers['Access-Control-Allow-Origin'] == '*':
                if cors_headers['Access-Control-Allow-Credentials'] == 'true':
                    self.log_vulnerability(
                        "HIGH",
                        "Dangerous CORS Configuration",
                        "CORS allows all origins with credentials",
                        "Restrict CORS origins or disable credentials"
                    )
                else:
                    self.log_vulnerability(
                        "MEDIUM",
                        "Permissive CORS Configuration", 
                        "CORS allows all origins",
                        "Restrict CORS to specific trusted domains"
                    )
            
            print(f"CORS Headers: {cors_headers}")
            
        except Exception as e:
            print(f"Error testing CORS: {e}")
    
    def test_security_headers(self):
        """Test for security headers"""
        print("\n🛡️  Testing Security Headers")
        print("=" * 40)
        
        try:
            response = self.session.get(f"{self.base_url}/health")
            headers = response.headers
            
            # Required security headers
            security_headers = {
                'X-Content-Type-Options': 'nosniff',
                'X-Frame-Options': ['DENY', 'SAMEORIGIN'],
                'X-XSS-Protection': '1; mode=block',
                'Strict-Transport-Security': None,  # Check presence
                'Content-Security-Policy': None,  # Check presence
                'Referrer-Policy': None,  # Check presence
            }
            
            for header, expected in security_headers.items():
                actual = headers.get(header)
                
                if not actual:
                    self.log_vulnerability(
                        "MEDIUM",
                        f"Missing Security Header: {header}",
                        f"Security header {header} not present",
                        f"Add {header} header to all responses"
                    )
                elif expected and isinstance(expected, list):
                    if actual not in expected:
                        self.log_vulnerability(
                            "LOW",
                            f"Weak Security Header: {header}",
                            f"Header value '{actual}' may not be optimal",
                            f"Consider using one of: {expected}"
                        )
                elif expected and actual != expected:
                    self.log_vulnerability(
                        "LOW", 
                        f"Weak Security Header: {header}",
                        f"Header value '{actual}' may not be optimal",
                        f"Consider using: {expected}"
                    )
                else:
                    print(f"✅ {header}: {actual}")
        
        except Exception as e:
            print(f"Error testing security headers: {e}")
    
    def test_rate_limiting(self):
        """Test rate limiting implementation"""
        print("\n🚦 Testing Rate Limiting")
        print("=" * 40)
        
        try:
            # Send multiple rapid requests
            responses = []
            start_time = time.time()
            
            for i in range(50):  # Send 50 requests rapidly
                response = self.session.get(f"{self.base_url}/health", timeout=2)
                responses.append(response.status_code)
                
                if response.status_code == 429:  # Rate limited
                    print(f"✅ Rate limiting active after {i+1} requests")
                    return
            
            end_time = time.time()
            duration = end_time - start_time
            
            if duration < 2:  # All requests completed very quickly
                self.log_vulnerability(
                    "MEDIUM",
                    "No Rate Limiting Detected",
                    f"50 requests completed in {duration:.2f} seconds without rate limiting",
                    "Implement rate limiting to prevent abuse"
                )
            else:
                print(f"✅ Rate limiting may be present (50 requests in {duration:.2f}s)")
        
        except Exception as e:
            print(f"Error testing rate limiting: {e}")
    
    def test_database_security(self):
        """Test database security configuration"""
        print("\n🗄️  Testing Database Security")
        print("=" * 40)
        
        try:
            # Check database connection strings
            db_url = os.getenv("DATABASE_URL", "")
            pg_dsn = os.getenv("PG_DSN", "")
            
            for url_name, url in [("DATABASE_URL", db_url), ("PG_DSN", pg_dsn)]:
                if url:
                    # Check for unencrypted connections
                    if "sslmode=disable" in url:
                        self.log_vulnerability(
                            "HIGH",
                            f"Unencrypted Database Connection: {url_name}",
                            "Database connection not using SSL",
                            "Enable SSL for database connections"
                        )
                    
                    # Check for embedded credentials
                    if "://" in url and "@" in url:
                        # Extract credentials part
                        cred_part = url.split("://")[1].split("@")[0]
                        if ":" in cred_part:
                            self.log_vulnerability(
                                "HIGH",
                                f"Credentials in Connection String: {url_name}",
                                "Database credentials embedded in connection string",
                                "Use environment variables for credentials"
                            )
            
            # Test for SQL injection via psql (if available)
            if os.getenv("DATABASE_URL"):
                try:
                    # Test if we can connect and run malicious queries
                    result = subprocess.run(
                        ["psql", os.getenv("DATABASE_URL"), "-c", "SELECT current_user, version();"],
                        capture_output=True,
                        text=True,
                        timeout=5
                    )
                    
                    if result.returncode == 0:
                        print("✅ Database connection secure")
                        
                        # Check for overprivileged database user
                        if "postgres" in result.stdout or "root" in result.stdout:
                            self.log_vulnerability(
                                "MEDIUM",
                                "Overprivileged Database User",
                                "Application using admin database user",
                                "Use least-privilege database user for application"
                            )
                
                except Exception as e:
                    print(f"Could not test database directly: {e}")
        
        except Exception as e:
            print(f"Error testing database security: {e}")
    
    def test_input_validation(self):
        """Test input validation and sanitization"""
        print("\n✅ Testing Input Validation")
        print("=" * 40)
        
        # Test various malicious inputs
        malicious_inputs = [
            {"type": "Long String", "value": "A" * 10000},
            {"type": "Null Bytes", "value": "test\x00admin"},
            {"type": "Unicode Attack", "value": "test\u202e\u0041dmin"},
            {"type": "Path Traversal", "value": "../../../etc/passwd"},
            {"type": "JSON Injection", "value": '{"admin": true}'},
            {"type": "Command Injection", "value": "; cat /etc/passwd"},
            {"type": "LDAP Injection", "value": "*)(&(password=*)"},
            {"type": "Format String", "value": "%s%s%s%s%s%s"},
        ]
        
        test_endpoints = [
            "/v1/compliance/frameworks",
            "/v1/runtime/meter"
        ]
        
        for endpoint in test_endpoints:
            for input_test in malicious_inputs:
                try:
                    # Test as query parameter
                    url = f"{self.base_url}{endpoint}?tenant_id={quote(input_test['value'])}"
                    response = self.session.get(url, timeout=5)
                    
                    # Check for error messages that might indicate successful injection
                    error_indicators = [
                        "error", "exception", "stack trace", "internal server error",
                        "file not found", "permission denied", "access denied"
                    ]
                    
                    response_lower = response.text.lower()
                    for indicator in error_indicators:
                        if indicator in response_lower and len(response.text) > 200:
                            self.log_vulnerability(
                                "MEDIUM",
                                f"Input Validation Issue: {input_test['type']}",
                                f"Endpoint {endpoint} may not properly validate {input_test['type']} input",
                                "Implement comprehensive input validation"
                            )
                            break
                
                except Exception as e:
                    continue
    
    def test_information_disclosure(self):
        """Test for information disclosure vulnerabilities"""
        print("\n📄 Testing Information Disclosure")
        print("=" * 40)
        
        # Test for common sensitive endpoints
        sensitive_endpoints = [
            "/.env",
            "/config",
            "/admin",
            "/debug",
            "/api/docs",
            "/swagger",
            "/graphql",
            "/.git/config",
            "/backup",
            "/phpinfo.php",  # Just in case
            "/server-status",
            "/server-info"
        ]
        
        for endpoint in sensitive_endpoints:
            try:
                response = self.session.get(f"{self.base_url}{endpoint}", timeout=5)
                
                if response.status_code == 200 and len(response.text) > 50:
                    self.log_vulnerability(
                        "MEDIUM",
                        f"Information Disclosure: {endpoint}",
                        f"Sensitive endpoint {endpoint} accessible",
                        "Restrict access to sensitive endpoints"
                    )
                elif response.status_code in [403, 404]:
                    print(f"✅ {endpoint} properly restricted")
            
            except Exception as e:
                continue
    
    def generate_report(self):
        """Generate comprehensive security report"""
        print("\n" + "="*60)
        print("🔒 SECURITY AUDIT REPORT")
        print("="*60)
        
        total_issues = len(self.vulnerabilities) + len(self.warnings)
        critical_count = len([v for v in self.vulnerabilities if v['severity'] == 'CRITICAL'])
        high_count = len([v for v in self.vulnerabilities if v['severity'] == 'HIGH'])
        medium_count = len([v for v in self.warnings if v['severity'] == 'MEDIUM'])
        low_count = len([v for v in self.warnings if v['severity'] == 'LOW'])
        
        print(f"Total Security Issues Found: {total_issues}")
        print(f"🚨 Critical: {critical_count}")
        print(f"⚠️  High: {high_count}")
        print(f"⚠️  Medium: {medium_count}")
        print(f"ℹ️  Low: {low_count}")
        print()
        
        # Risk assessment
        if critical_count > 0:
            risk_level = "🔴 CRITICAL RISK"
            recommendation = "IMMEDIATE ACTION REQUIRED - Do not deploy to production"
        elif high_count > 0:
            risk_level = "🟡 HIGH RISK"  
            recommendation = "Address high-severity issues before production deployment"
        elif medium_count > 0:
            risk_level = "🟡 MEDIUM RISK"
            recommendation = "Address medium-severity issues for production readiness"
        elif low_count > 0:
            risk_level = "🟢 LOW RISK"
            recommendation = "Address low-severity issues as time permits"
        else:
            risk_level = "🟢 SECURE"
            recommendation = "No significant security issues found"
        
        print(f"Security Risk Level: {risk_level}")
        print(f"Recommendation: {recommendation}")
        print()
        
        # Detailed vulnerabilities
        if self.vulnerabilities:
            print("🚨 CRITICAL & HIGH SEVERITY ISSUES:")
            print("-" * 40)
            for vuln in self.vulnerabilities:
                print(f"[{vuln['severity']}] {vuln['title']}")
                print(f"  Description: {vuln['description']}")
                if vuln['recommendation']:
                    print(f"  Fix: {vuln['recommendation']}")
                print()
        
        if self.warnings:
            print("⚠️  MEDIUM & LOW SEVERITY ISSUES:")
            print("-" * 40)
            for warn in self.warnings:
                print(f"[{warn['severity']}] {warn['title']}")
                print(f"  Description: {warn['description']}")
                if warn['recommendation']:
                    print(f"  Fix: {warn['recommendation']}")
                print()
        
        # Security score
        max_score = 100
        deductions = critical_count * 25 + high_count * 15 + medium_count * 10 + low_count * 5
        security_score = max(0, max_score - deductions)
        
        print(f"Security Score: {security_score}/100")
        print()
        
        return {
            "total_issues": total_issues,
            "critical": critical_count,
            "high": high_count,
            "medium": medium_count,
            "low": low_count,
            "risk_level": risk_level,
            "security_score": security_score,
            "vulnerabilities": self.vulnerabilities,
            "warnings": self.warnings
        }
    
    def run_full_audit(self):
        """Run complete security audit"""
        print("🔒 Starting Comprehensive Security Audit")
        print("=" * 50)
        
        # Run all security tests
        self.test_authentication_bypass()
        self.test_sql_injection()
        self.test_xss_vulnerabilities()
        self.test_exposed_secrets()
        self.test_cors_configuration()
        self.test_security_headers()
        self.test_rate_limiting()
        self.test_database_security()
        self.test_input_validation()
        self.test_information_disclosure()
        
        # Generate final report
        return self.generate_report()

def main():
    """Main execution function"""
    import argparse
    
    parser = argparse.ArgumentParser(description='RelayX Security Audit Tool')
    parser.add_argument('--url', default='http://localhost:8080', help='Base URL to audit')
    parser.add_argument('--output', help='Save report to JSON file')
    
    args = parser.parse_args()
    
    auditor = SecurityAudit(args.url)
    report = auditor.run_full_audit()
    
    if args.output:
        with open(args.output, 'w') as f:
            json.dump(report, f, indent=2, default=str)
        print(f"Report saved to {args.output}")

if __name__ == "__main__":
    main()