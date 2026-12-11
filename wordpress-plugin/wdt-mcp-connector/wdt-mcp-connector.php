<?php
/**
 * Plugin Name: WDT MCP Connector
 * Description: Connects this WordPress site to your WDT MCP Server. Adds a secure status route, a Check connection screen, a button that creates an Application Password for the server, and reports whether the Social Hub plugin is readable.
 * Version: 0.1.0
 * Requires at least: 5.8
 * Requires PHP: 7.4
 * Author: Wedev Thrones
 * Author URI: https://www.wedevthrones.com
 * License: GPL-2.0-or-later
 * Text Domain: wdt-mcp-connector
 */

if ( ! defined( 'ABSPATH' ) ) {
	exit;
}

define( 'WDT_HUBC_VERSION', '0.1.0' );

final class WDT_Hub_Connector {
	const OPT  = 'wdt_hubc_settings';
	const SLUG = 'wdt-mcp-connector';

	public static function init() {
		add_action( 'rest_api_init', array( __CLASS__, 'routes' ) );
		add_action( 'admin_menu', array( __CLASS__, 'menu' ) );
		add_action( 'admin_post_wdt_hubc_save', array( __CLASS__, 'handle_save' ) );
		add_action( 'admin_post_wdt_hubc_check', array( __CLASS__, 'handle_check' ) );
		add_action( 'admin_post_wdt_hubc_apppass', array( __CLASS__, 'handle_apppass' ) );
	}

	/* ---------- the status route the MCP Server calls ---------- */

	public static function routes() {
		register_rest_route(
			'wdt-hub/v1',
			'/status',
			array(
				'methods'             => 'GET',
				'callback'            => array( __CLASS__, 'r_status' ),
				'permission_callback' => array( __CLASS__, 'can' ),
			)
		);
	}

	public static function can() {
		return current_user_can( 'manage_options' );
	}

	public static function r_status() {
		return rest_ensure_response( self::status() );
	}

	/** What this site can tell the MCP Server about itself. */
	public static function status() {
		$social = array(
			'installed' => false,
			'readable'  => false,
			'summary'   => '',
			'modules'   => array(),
		);
		if ( class_exists( 'WDT_Core' ) ) {
			$social['installed'] = true;
			if ( defined( 'WDT_SOCIAL_CORE_VERSION' ) ) {
				$social['version'] = WDT_SOCIAL_CORE_VERSION;
			}
			foreach ( WDT_Core::instance()->get_modules() as $m ) {
				$social['modules'][] = $m['name'] . ' ' . $m['version'];
			}
			if ( class_exists( 'WDT_Queue' ) ) {
				try {
					$c                  = WDT_Queue::counts();
					$social['readable'] = true;
					$social['summary']  = 'Queue: ' . (int) $c['scheduled'] . ' scheduled, ' . (int) $c['draft'] . ' drafts, ' . (int) $c['posted'] . ' posted, ' . (int) $c['failed'] . ' failed.';
				} catch ( Throwable $e ) {
					$social['summary'] = 'The queue could not be read: ' . $e->getMessage();
				}
			} else {
				$social['summary'] = 'The Social Hub core is active but its queue class is missing.';
			}
		}
		return array(
			'plugin_version'        => WDT_HUBC_VERSION,
			'wp_version'            => get_bloginfo( 'version' ),
			'php_version'           => PHP_VERSION,
			'site_url'              => home_url(),
			'https'                 => is_ssl(),
			'permalinks'            => '' !== (string) get_option( 'permalink_structure' ),
			'application_passwords' => function_exists( 'wp_is_application_passwords_available' ) ? (bool) wp_is_application_passwords_available() : false,
			'timezone'              => wp_timezone_string(),
			'social_hub'            => $social,
		);
	}

	/* ---------- admin screen: Settings, MCP Connector ---------- */

	public static function menu() {
		add_options_page( 'MCP Connector', 'MCP Connector', 'manage_options', self::SLUG, array( __CLASS__, 'page' ) );
	}

	private static function back() {
		wp_safe_redirect( admin_url( 'options-general.php?page=' . self::SLUG ) );
		exit;
	}

	public static function handle_save() {
		if ( ! current_user_can( 'manage_options' ) ) {
			wp_die( 'You do not have permission to do this.' );
		}
		check_admin_referer( 'wdt_hubc_save' );
		$addr = isset( $_POST['server'] ) ? esc_url_raw( trim( wp_unslash( $_POST['server'] ) ) ) : '';
		update_option( self::OPT, array( 'server' => untrailingslashit( $addr ) ), false );
		set_transient( 'wdt_hubc_flash', 'Saved.', 120 );
		self::back();
	}

	private static function run_checks() {
		$items = array();
		$add   = function ( $label, $status, $detail ) use ( &$items ) {
			$items[] = array( $label, $status, $detail );
		};

		$opt    = get_option( self::OPT, array() );
		$server = ( is_array( $opt ) && ! empty( $opt['server'] ) ) ? $opt['server'] : '';
		if ( '' === $server ) {
			$add( 'MCP Server address', 'warn', 'Enter the server address first.' );
		} else {
			$r = wp_remote_get( $server . '/healthz', array( 'timeout' => 10 ) );
			if ( is_wp_error( $r ) ) {
				$add( 'Reach the MCP Server', 'fail', 'This site could not reach it: ' . $r->get_error_message() );
			} else {
				$code = (int) wp_remote_retrieve_response_code( $r );
				$d    = json_decode( wp_remote_retrieve_body( $r ), true );
				if ( 200 === $code && is_array( $d ) && ! empty( $d['status'] ) ) {
					$add( 'Reach the MCP Server', 'ok', 'Reachable. Server version ' . ( isset( $d['version'] ) ? $d['version'] : 'unknown' ) . '.' );
				} else {
					$add( 'Reach the MCP Server', 'fail', 'The address answered with HTTP ' . $code . ', which does not look like the MCP Server.' );
				}
			}
		}

		$add( 'HTTPS', is_ssl() ? 'ok' : 'warn', is_ssl() ? 'This site uses HTTPS.' : 'This site is not on HTTPS. Application Passwords normally need it.' );
		$pretty = '' !== (string) get_option( 'permalink_structure' );
		$add( 'Pretty permalinks', $pretty ? 'ok' : 'warn', $pretty ? 'Enabled.' : 'Turn them on in Settings, Permalinks, or the REST API address may not work.' );

		$user = wp_get_current_user();
		$ap   = function_exists( 'wp_is_application_passwords_available_for_user' ) && wp_is_application_passwords_available_for_user( $user );
		$add( 'Application Passwords', $ap ? 'ok' : 'fail', $ap ? 'Available for your account.' : 'Not available for your account. The server cannot log in without them.' );

		$st = self::status();
		$sh = $st['social_hub'];
		if ( ! $sh['installed'] ) {
			$add( 'Social Hub plugin', 'warn', 'Not installed on this site.' );
		} elseif ( $sh['readable'] ) {
			$add( 'Social Hub plugin', 'ok', 'Installed and readable. ' . $sh['summary'] );
		} else {
			$add( 'Social Hub plugin', 'warn', 'Installed but not readable. ' . $sh['summary'] );
		}
		return $items;
	}

	public static function handle_check() {
		if ( ! current_user_can( 'manage_options' ) ) {
			wp_die( 'You do not have permission to do this.' );
		}
		check_admin_referer( 'wdt_hubc_check' );
		set_transient( 'wdt_hubc_check', self::run_checks(), 600 );
		self::back();
	}

	public static function handle_apppass() {
		if ( ! current_user_can( 'manage_options' ) ) {
			wp_die( 'You do not have permission to do this.' );
		}
		check_admin_referer( 'wdt_hubc_apppass' );
		if ( ! class_exists( 'WP_Application_Passwords' ) ) {
			set_transient( 'wdt_hubc_flash', 'This WordPress version has no Application Passwords.', 120 );
			self::back();
		}
		$user = wp_get_current_user();
		$r    = WP_Application_Passwords::create_new_application_password( $user->ID, array( 'name' => 'WDT MCP Server ' . gmdate( 'Y-m-d H:i' ) ) );
		if ( is_wp_error( $r ) ) {
			set_transient( 'wdt_hubc_flash', $r->get_error_message(), 120 );
		} else {
			set_transient( 'wdt_hubc_pass', array( 'user' => $user->user_login, 'pass' => $r[0] ), 300 );
		}
		self::back();
	}

	private static function button( $action, $label, $primary = false ) {
		echo '<form method="post" action="' . esc_url( admin_url( 'admin-post.php' ) ) . '" style="display:inline-block;margin:0 8px 8px 0">';
		echo '<input type="hidden" name="action" value="' . esc_attr( $action ) . '">';
		wp_nonce_field( $action );
		echo '<button type="submit" class="button' . ( $primary ? ' button-primary' : '' ) . '">' . esc_html( $label ) . '</button></form>';
	}

	public static function page() {
		if ( ! current_user_can( 'manage_options' ) ) {
			wp_die( 'You do not have permission to view this page.' );
		}
		$opt    = get_option( self::OPT, array() );
		$server = ( is_array( $opt ) && ! empty( $opt['server'] ) ) ? $opt['server'] : '';

		echo '<div class="wrap"><h1>MCP Connector</h1>';
		$fl = get_transient( 'wdt_hubc_flash' );
		if ( $fl ) {
			delete_transient( 'wdt_hubc_flash' );
			echo '<div class="notice notice-info"><p>' . esc_html( $fl ) . '</p></div>';
		}
		echo '<p style="max-width:800px">This plugin connects the site to your WDT MCP Server. The server logs in with an Application Password, and this site reports its health and whether the Social Hub plugin can be read.</p>';

		echo '<h2>1. MCP Server address</h2>';
		echo '<form method="post" action="' . esc_url( admin_url( 'admin-post.php' ) ) . '">';
		echo '<input type="hidden" name="action" value="wdt_hubc_save">';
		wp_nonce_field( 'wdt_hubc_save' );
		echo '<input type="url" class="regular-text" name="server" value="' . esc_attr( $server ) . '" placeholder="http://127.0.0.1:8090"> ';
		echo '<button type="submit" class="button">Save</button>';
		echo '<p class="description">On the same phone as the server, use http://127.0.0.1:8090. For any other site, use the public address of your server.</p></form>';

		echo '<h2>2. Check connection</h2>';
		self::button( 'wdt_hubc_check', 'Check connection', true );
		$res = get_transient( 'wdt_hubc_check' );
		if ( is_array( $res ) ) {
			echo '<table class="widefat striped" style="max-width:900px"><thead><tr><th>Check</th><th>Result</th><th>Details</th></tr></thead><tbody>';
			$colors = array( 'ok' => '#059669', 'warn' => '#b45309', 'fail' => '#b91c1c' );
			foreach ( $res as $row ) {
				echo '<tr><td>' . esc_html( $row[0] ) . '</td><td style="font-weight:600;color:' . esc_attr( $colors[ $row[1] ] ) . '">' . esc_html( strtoupper( $row[1] ) ) . '</td><td>' . esc_html( $row[2] ) . '</td></tr>';
			}
			echo '</tbody></table>';
		}

		echo '<h2 style="margin-top:24px">3. Application Password for the server</h2>';
		echo '<p style="max-width:800px">Creates a new Application Password for your account. It is shown once. Paste it, with your username, into the MCP Server under Sites, Add a site.</p>';
		self::button( 'wdt_hubc_apppass', 'Create an Application Password' );
		$pw = get_transient( 'wdt_hubc_pass' );
		if ( is_array( $pw ) ) {
			delete_transient( 'wdt_hubc_pass' );
			echo '<div class="notice notice-success inline"><p>Username: <code>' . esc_html( $pw['user'] ) . '</code><br>Application Password (copy it now, it will not be shown again): <code>' . esc_html( $pw['pass'] ) . '</code></p></div>';
		}
		echo '</div>';
	}
}

add_action( 'plugins_loaded', array( 'WDT_Hub_Connector', 'init' ), 12 );
