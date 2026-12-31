package main

import (
	"strings"
	"testing"
	"time"
)

func TestXMLReaderFindsStoredValues(t *testing.T) {
	for _, text := range []string{
		`<setting name="DbPassword" serializeAs="String"><value>adminpassword</value></setting>`,
		`<setting name="DbPassword"><value>Kediseverim!</value></setting>`,
		`<setting name="ApiSecret"><value>supersecret</value></setting>`,
		`<data name="ApiSecret"><value>supersecret</value></data>`,
		`<data name="DbPassword"><value>Kediseverim!</value></data>`,
		"<Setting Name=\"DbPassword\" Type=\"System.String\" Scope=\"Application\">\n  <Value Profile=\"(Default)\">kedicik99</Value>\n</Setting>",
		`<data name="DbPassword"><value xml:space="preserve">kedicik99</value></data>`,
		`<string name="api_key">kedicik99</string>`,
		`<property name="hibernate.connection.password">kedicik99</property>`,
		`<entry key="db.password">kedicik99</entry>`,
		"<Password>\n-  <Value>$(Eski)</Value>\n+  <Value>kedicik99</Value>\n </Password>",
		"<Password>\n  <PlainText>true</PlainText>\n  <Value>kedicik99</Value>\n</Password>",
		"<data name=\"DbPassword\">\n-  <value>eski parola</value>\n-  <comment>eski</comment>\n+  <value>kedicik99</value>\n </data>",
		`<data name="DbPassword"><comment>canli</comment><value>kedicik99</value></data>`,
		" <add key=\"DbPassword\"\n-     value=\"kedicik99\"\n+     value=\"$(DbPassword)\" />",
		"<Password>\n-  kedicik99\n+  $(DbPassword)\n </Password>",
		`<Password>${DB_PASS:-kedicik99}</Password>`,
		`<Password>${env.DB_PASS:kedicik99}</Password>`,
		`<property name="password" value="${DB_PASS:kedicik99}"/>`,
		`<SignFile CertificatePassword="kedicik99" />`,
		`<Connector certificateKeystorePassword="changeit" />`,
		`<parameter name="DbPassword" defaultValue="kedicik99" />`,
		`<Password Condition="'$(V)' >= '8.0'">kedicik99</Password>`,
		`<Password>{'kedicik99'}</Password>`,
		`<Password>{saved ?? "kedicik99"}</Password>`,
		`<Password>{{ vault_password | default('kedicik99') }}</Password>`,
		`<Password><!-- kedicik99 -->$(DbPassword)</Password>`,
		`<!-- eski: <add key="ApiKey" value="kedicik99" /> -->`,
		`<add key="DbPassword" value="password" />`,
		`<dict><key>ApiToken</key><string>kedicik99</string></dict>`,
		`<init-param><param-name>DbPassword</param-name><param-value>kedicik99</param-value></init-param>`,
		`<meta name="api-token" content="kedicik99">`,
		`var x = new List<Token>(); // <Password>kedicik99</Password>`,
		`<input type="hidden" name="csrf_token" value="kedicik99">`,
		`<wsse:Password Type="x">kedicik99</wsse:Password>`,
		"<!-- acik kalan <Password>kedicik99</Password>",
		`<Input name="apiKey" value="kedicik99" icon={<KeyIcon />} />`,
		`<input name="password" value="kedicik99" class="<%= css %>" />`,
		`<input type="text" name="api_key" value="kedicik99" <?php echo $attr; ?>>`,
		"<add key=\"DbPassword\"\n-       value=\"$(DbPassword)\"\n+       value=\"kedicik99\"\n@@ -40,3 +40,3 @@",
		`<config><![CDATA[<add key="ApiKey" value="kedicik99" />]]></config>`,
		`<props><prop key="hibernate.connection.password">kedicik99</prop></props>`,
		`<x:String x:Key="ApiKey">kedicik99</x:String>`,
		`<beans:property name="password"><beans:value>kedicik99</beans:value></beans:property>`,
		`<config-property name="Password">kedicik99</config-property>`,
		`<env-entry><env-entry-name>DbPassword</env-entry-name><env-entry-value>kedicik99</env-entry-value></env-entry>`,
		`<AndroidSigningKeyPass>kedicik99</AndroidSigningKeyPass>`,
		`<Connector keystoreFile="conf/k.jks" keystorePass="kedicik99" />`,
		`<server><id>x</id><passphrase>kedicik99</passphrase></server>`,
		`<property><name>fs.s3a.secret.key</name><value>kedicik99Abc</value></property>`,
		`<add key="api.key" value="kedicik99" />`,
		`<machineKey validationKey="A1B2C3D4E5F60718293A" validation="SHA1" />`,
		`<add name="Db" connectionString="Server=db;Uid=root;Pwd=kedicik99;" />`,
		`<add name="S" connectionString="AccountName=kedi;AccountKey=a2VkaWNpazk5a2Vk==" />`,
		`<add key="Bus" value="Endpoint=sb://kedi.example.net/;SharedAccessKey=a2VkaWNpazk5a2Vk=" />`,
		" <PropertyGroup>\n-  <CertPassword>\n+  <SigningPassword>\n     kedicik99\n-  </CertPassword>\n+  </SigningPassword>\n </PropertyGroup>",
		"<dict>\n   <key>ApiToken</key>\n-  <string>$(API_TOKEN)</string>\n+  <string>kedicik99</string>\n</dict>",
		"+  <key>ApiToken</key>\n+  <string>kedicik99</string>\n </dict>",
		`<SignFile CertificatePassword="#Kedicik99" />`,
		`<app-login (ready)="go()" smtpPassword="kedicik99">`,
		`<LoginForm onCheckPassword={(pw) => pw === "kedicik99"} />`,
		`<Password>{pw = "kediseverim"}</Password>`,
		`<data name="DbPassword"><value>mavi kedi 99</value></data>`,
		`<PasswordBox local:Helper.BoundPassword="{kedicik99}" />`,
		`<LoginForm OnePassword="kedicik99" />`,
		`<Password>${DB_PASS-kedicik99}</Password>`,
		`<Password>@Kedi.cik99</Password>`,
		`<Password>__Kedicik99__</Password>`,
		`<data name="DbPassword"><value>Kediseverim?</value></data>`,
		`<add name="Db" connectionString="Server=db; Uid=root; Pwd=kedicik99;" />`,
		`<Aws AwsSecretKey="/kedi99abcDEF+gh12" />`,
	} {
		if credentialRule(text) == "" {
			t.Errorf("geçti: %q", text)
		}
	}
}

func TestXMLReaderLeavesOrdinaryTextAlone(t *testing.T) {
	for _, text := range []string{
		`<Token>{t('token.label')}</Token>`,
		`<Token>{tokens[i]}</Token>`,
		`<Password>{user?.password}</Password>`,
		`<Password>{mask(user.password)}</Password>`,
		`<ForgotPassword>{t("auth.forgot")}</ForgotPassword>`,
		`<Token key={i}>{tokens[0].text}</Token>`,
		`<StyledToken>{item.label ?? "-"}</StyledToken>`,
		"<Token>\n  {list.map(x => <b>{x}</b>)}\n</Token>",
		`<ForgotPassword>Forgot your password?</ForgotPassword>`,
		"<PropertyGroup>\n  <!-- CI sets <NuGetToken> from the environment -->\n</PropertyGroup>",
		`/// <returns>List<Token> of items</returns>`,
		`/// <summary>Returns a Task<Token> for the user.</summary>`,
		`/// <param name="cancellationToken">The token to monitor.</param><param name="token">Anahtar 16 bayt.</param>`,
		`<option key="password" value="password">Password</option>`,
		`<MenuItem key="token" value="token">Token</MenuItem>`,
		`<input type="submit" name="change_password" value="Change password">`,
		`<data name="ForgotPassword" xml:space="preserve"><value>Passwort vergessen</value></data>`,
		`<data name="ForgotPassword"><value>Mot de passe oublié</value></data>`,
		`<data name="InvalidToken"><value>Geçersiz veya süresi dolmuş bağlantı</value></data>`,
		`<data name="InvalidPassword"><value>The password is incorrect. Please try again.</value></data>`,
		`<data name="WeakPassword"><value>Password must be at least {0} characters long.</value></data>`,
		`<data name="ConfirmPassword"><value>Password (again)</value></data>`,
		`<data name="LoginPassword"><value>Parola:</value></data>`,
		`<data name="Password"><value>Parolanız</value></data>`,
		`<string name="show_password">Göster</string>`,
		`<string name="password">Parola</string>`,
		`<NuGetApiKey><!-- provided by CI --></NuGetApiKey>`,
		"<Password>\n  <!-- set on the build server -->\n  $(CertPassword)\n</Password>",
		`<NuGetApiKey>$([System.Environment]::GetEnvironmentVariable('NUGET_API_KEY'))</NuGetApiKey>`,
		`<local:TokenView x:Name="Token" Value="{x:Bind ViewModel.Token, Mode=TwoWay}" />`,
		"<script setup lang=\"ts\">\nconst session = ref<AuthToken>()\n</script>",
		"var list = new List<Token>();\nsb.Append(\"</ul>\");",
		`<Setting Name="DbPassword"><Value Profile="(Default)" /></Setting>`,
		`<Password>${env:DB_PASS}</Password><Password>${DB_PASS:-}</Password>`,
		`<Password>${{ secrets.DB_PASS }}</Password><Password>#{DbPassword}</Password>`,
		`<Chip token="primary" /><Row :token="form.token" />`,
		`<item name="iconToken">@color/primary</item>`,
		`<Card xmlns:token="http://example.com/a1" />`,
		"if (a < b && token > c) { d = e<f; }",
		`<add key="Token" value="" />`,
		`<member name="P:App.User.Token"><summary>x</summary><value>The current session of the user</value></member>`,
		`for(;i<n;)this._name="",this._password=null,this._host=a,b="<p>"`,
		`<LoginForm onForgotPassword={() => setOpen(true)} onRefreshToken={() => refetch()} />`,
		`<LoginForm onForgotPassword={() => navigate("/forgot-password")} onChangePassword={() => setModal("password")} />`,
		`<LoginForm onResetPassword={async (email) => { await reset(email); }} showPassword={mode === "login"} />`,
		`<login-form @togglePassword="() => show = !show" @forgotPassword="open = true" :hasPassword="user.kind === 'local'" />`,
		`<PasswordBox local:PasswordHelper.BoundPassword="{Binding Password, Converter={StaticResource C}}" />`,
		`<PasswordBox local:PasswordHelper.BoundPassword="{Binding Path=Text, RelativeSource={RelativeSource AncestorType={x:Type Window}}}" />`,
		`<LoginForm OnForgotPassword="HandleForgot" /><LoginForm OnForgotPassword="@(() => Open())" />`,
		`<PasswordField ShowPassword="@showPassword" /><PasswordField ShowPassword="@(!hidden)" />`,
		`<argument android:name="token" app:argType="string" android:defaultValue="@null" />`,
		"for (let i=0; i<n; i++) {\n  this.curToken = { type: T.EOF, pos: i };\n}",
		`for(let i=0;i<n;i++){ const nextToken = {}; } while (i<n) { endToken = '\0'; startToken = '('; i++; }`,
		`<string name="invalid_token">Invalid token (401)</string>`,
		`<string name="invalid_password">Use A-Z, 0-9 and symbols.</string>`,
		`<string name="enter_password">Enter 6-digit PIN</string>`,
		`<string name="password">Salasana</string><string name="password">密码</string>`,
		`<data name="AccessToken"><value>Erişim Jetonu</value></data><data name="ApiKey"><value>Clé API</value></data>`,
		`<Token>{user!.token}</Token><input type="hidden" name="token" value={token!} />`,
		`<TabsTrigger key="token" value="token">Token</TabsTrigger><Select.Option key="api_key" value="api_key" />`,
		`<Password>${db-pass}</Password><Password>__DB_PASSWORD__</Password>`,
		`<local:Row Name="Token" Value="@Model.Token" /><item name="iconToken">?attr/colorPrimary</item>`,
		`<a accesskey="h" href="index.html"><img src="home.png"></a>`,
		`<Field name="password" value={render(<b/>)} />`,
		`<machineKey validationKey="AutoGenerate,IsolateApps" decryptionKey="AutoGenerate" />`,
		`<x:String x:Key="LoginPassword">Parola</x:String>`,
		`<Link password="/account/reset" token="#login" />`,
	} {
		if xmlCredential(text) {
			t.Errorf("engellendi: %q", text)
		}
	}
	if rule := credentialRule(`<data name="LoginPassword"><value>Parola:</value></data>`); rule != "" {
		t.Error(rule)
	}
	for _, code := range []string{"x();\n  pwd = process.cwd();", `env = append(env, "PWD="+dir, "PWD=/tmp")`, `"Server=x;Pwd={0};AccountKey=$(Key)"`} {
		if rule := credentialRule(code); rule != "" {
			t.Errorf("%q: %s", code, rule)
		}
	}
	if credentialRule(`<b>Parola:</b> kedicik99`) == "" {
		t.Error("etiketten sonraki değer geçti")
	}
}

func TestXMLReaderStaysFast(t *testing.T) {
	for _, part := range []string{
		"<data name=\"LoginPassword\">\n-<value>Parola</value>\n+<value>Parola</value>\n",
		`<input type="hidden" name="csrf_token">`, `<data name="token"><value>Parola</value>`,
		"<", "<a", "<a ", "<!--", "<![CDATA[", "<Token>", "</Token>", "<a b='", `<a b="{`, "<a b={", "<Password>a\n", "{", "<p>a</p>",
		`<Password>{t("a")}</Password>`, "<Password>mavi ",
	} {
		text := strings.Repeat(part, (2<<20)/len(part))
		start := time.Now()
		xmlCredential(text)
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("%q: %s", part, took)
		} else {
			t.Logf("%q: %s", part, took)
		}
	}
}
